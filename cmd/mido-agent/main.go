package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gowebpki/jcs"

	"github.com/colinqd/mido-debian/internal/config"
	"github.com/colinqd/mido-debian/internal/identity"
	"github.com/colinqd/mido-debian/internal/mailbox/cursorstore"
	"github.com/colinqd/mido-debian/internal/mailbox/ercphandler"
	mailimap "github.com/colinqd/mido-debian/internal/mailbox/imap"
	"github.com/colinqd/mido-debian/internal/mailbox/outbound"
	mailoutbox "github.com/colinqd/mido-debian/internal/mailbox/outbox"
	"github.com/colinqd/mido-debian/internal/mailbox/outboxworker"
	mailrunner "github.com/colinqd/mido-debian/internal/mailbox/runner"
	"github.com/colinqd/mido-debian/internal/mailbox/secretfile"
	mailsmtp "github.com/colinqd/mido-debian/internal/mailbox/smtp"
	"github.com/colinqd/mido-debian/internal/replay"
	"github.com/colinqd/mido-debian/internal/service"
	sessioncoord "github.com/colinqd/mido-debian/internal/session"
	"github.com/colinqd/mido-debian/internal/trust"
)

var version = "dev"

const maxPublicBundleBytes = 4096

type peerSummary struct {
	DeviceID    string       `json:"device_id"`
	Fingerprint string       `json:"fingerprint"`
	Status      trust.Status `json:"status"`
	AddedAt     int64        `json:"added_at"`
	ApprovedAt  int64        `json:"approved_at,omitempty"`
	RevokedAt   int64        `json:"revoked_at,omitempty"`
}

type importResult struct {
	DeviceID    string `json:"device_id"`
	Fingerprint string `json:"fingerprint"`
	Status      string `json:"status"`
	NextStep    string `json:"next_step"`
}

type peerResult struct {
	DeviceID string `json:"device_id"`
	Status   string `json:"status"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "identity":
			return runIdentity(args[1:], stdout, stderr)
		case "peer":
			return runPeer(args[1:], stdout, stderr)
		case "session":
			return runSession(args[1:], stdout, stderr)
		case "mail":
			return runMail(args[1:], stdout, stderr)
		case "help", "-h", "--help":
			printUsage(stdout)
			return 0
		}
	}

	flags := flag.NewFlagSet("mido-agent", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", "config.json", "path to non-secret JSON configuration")
	showVersion := flags.Bool("version", false, "print version")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected positional arguments")
		printUsage(stderr)
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, version)
		return 0
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(stderr, "configuration invalid:", err)
		return 2
	}
	fmt.Fprintf(stdout, "configuration valid; device=%q; mailbox_auth=%s; state_dir=%q\n",
		cfg.Device.Label, cfg.Mailbox.Auth, cfg.Runtime.StateDir)
	fmt.Fprintln(stdout, "mailbox transport is not enabled in this CLI build")
	return 0
}

func runIdentity(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "identity requires init or show")
		return 2
	}
	action := args[0]
	if action != "init" && action != "show" {
		fmt.Fprintf(stderr, "unknown identity action %q\n", action)
		return 2
	}

	flags := flag.NewFlagSet("mido-agent identity "+action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	stateDir := flags.String("state-dir", "", "absolute private state directory")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if flags.NArg() != 0 || *stateDir == "" {
		fmt.Fprintln(stderr, "identity command requires --state-dir and no positional arguments")
		return 2
	}

	var device *identity.Identity
	var err error
	if action == "init" {
		device, err = identity.LoadOrCreate(*stateDir)
	} else {
		device, err = identity.Load(*stateDir)
	}
	if err != nil {
		fmt.Fprintln(stderr, "identity operation failed:", err)
		return 1
	}
	if err := writeJSON(stdout, device.PublicBundle()); err != nil {
		fmt.Fprintln(stderr, "write public identity bundle:", err)
		return 1
	}
	return 0
}

func runPeer(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "peer requires import, approve, list, or revoke")
		return 2
	}
	action := args[0]
	switch action {
	case "import", "approve", "list", "revoke":
	default:
		fmt.Fprintf(stderr, "unknown peer action %q\n", action)
		return 2
	}

	flags := flag.NewFlagSet("mido-agent peer "+action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	stateDir := flags.String("state-dir", "", "absolute private state directory")
	bundlePath := flags.String("bundle", "", "path to a public identity bundle JSON file")
	deviceID := flags.String("device-id", "", "peer DeviceID")
	fingerprint := flags.String("fingerprint", "", "100-bit fingerprint checked out of band")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if flags.NArg() != 0 || *stateDir == "" {
		fmt.Fprintln(stderr, "peer command requires --state-dir and no positional arguments")
		return 2
	}

	store, err := trust.New(*stateDir)
	if err != nil {
		fmt.Fprintln(stderr, "open peer trust store:", err)
		return 1
	}

	switch action {
	case "import":
		if *bundlePath == "" || *deviceID != "" || *fingerprint != "" {
			fmt.Fprintln(stderr, "peer import requires only --bundle and --state-dir")
			return 2
		}
		bundle, err := readPublicBundle(*bundlePath)
		if err != nil {
			fmt.Fprintln(stderr, "read peer public bundle:", err)
			return 1
		}
		code, err := store.ImportPending(bundle, time.Now().UTC().Unix())
		if err != nil {
			fmt.Fprintln(stderr, "import peer:", err)
			return 1
		}
		result := importResult{
			DeviceID:    bundle.DeviceID,
			Fingerprint: code,
			Status:      string(trust.StatusPending),
			NextStep:    "compare this fingerprint with the peer over an independent authenticated channel, then run peer approve",
		}
		if err := writeJSON(stdout, result); err != nil {
			fmt.Fprintln(stderr, "write import result:", err)
			return 1
		}
		return 0

	case "approve":
		if *deviceID == "" || *fingerprint == "" || *bundlePath != "" {
			fmt.Fprintln(stderr, "peer approve requires --device-id and --fingerprint")
			return 2
		}
		if err := store.Approve(*deviceID, *fingerprint, time.Now().UTC().Unix()); err != nil {
			fmt.Fprintln(stderr, "approve peer:", err)
			return 1
		}
		return writePeerResult(stdout, stderr, *deviceID, trust.StatusTrusted)

	case "list":
		if *bundlePath != "" || *deviceID != "" || *fingerprint != "" {
			fmt.Fprintln(stderr, "peer list accepts only --state-dir")
			return 2
		}
		records := store.List()
		summaries := make([]peerSummary, 0, len(records))
		for _, record := range records {
			summaries = append(summaries, peerSummary{
				DeviceID:    record.Bundle.DeviceID,
				Fingerprint: record.Fingerprint,
				Status:      record.Status,
				AddedAt:     record.AddedAt,
				ApprovedAt:  record.ApprovedAt,
				RevokedAt:   record.RevokedAt,
			})
		}
		if err := writeJSON(stdout, summaries); err != nil {
			fmt.Fprintln(stderr, "write peer list:", err)
			return 1
		}
		return 0

	case "revoke":
		if *deviceID == "" || *bundlePath != "" || *fingerprint != "" {
			fmt.Fprintln(stderr, "peer revoke requires only --device-id and --state-dir")
			return 2
		}
		if err := store.Revoke(*deviceID, time.Now().UTC().Unix()); err != nil {
			fmt.Fprintln(stderr, "revoke peer:", err)
			return 1
		}
		return writePeerResult(stdout, stderr, *deviceID, trust.StatusRevoked)
	}
	return 2
}

func readPublicBundle(path string) (identity.PublicBundle, error) {
	if path == "" {
		return identity.PublicBundle{}, errors.New("bundle path is required")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return identity.PublicBundle{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return identity.PublicBundle{}, errors.New("bundle path must be a regular file, not a symlink")
	}
	if info.Size() > maxPublicBundleBytes {
		return identity.PublicBundle{}, errors.New("public bundle exceeds size limit")
	}
	file, err := os.Open(path)
	if err != nil {
		return identity.PublicBundle{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxPublicBundleBytes+1))
	if err != nil {
		return identity.PublicBundle{}, err
	}
	if len(data) > maxPublicBundleBytes {
		return identity.PublicBundle{}, errors.New("public bundle exceeds size limit")
	}

	canonical, err := jcs.Transform(data)
	if err != nil {
		return identity.PublicBundle{}, fmt.Errorf("public bundle JSON is invalid: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.DisallowUnknownFields()
	var bundle identity.PublicBundle
	if err := decoder.Decode(&bundle); err != nil {
		return identity.PublicBundle{}, fmt.Errorf("decode public bundle: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return identity.PublicBundle{}, errors.New("public bundle contains trailing JSON")
	}
	if err := identity.ValidatePublicBundle(bundle); err != nil {
		return identity.PublicBundle{}, err
	}
	return bundle, nil
}

func writePeerResult(stdout, stderr io.Writer, deviceID string, status trust.Status) int {
	if err := writeJSON(stdout, peerResult{DeviceID: deviceID, Status: string(status)}); err != nil {
		fmt.Fprintln(stderr, "write peer result:", err)
		return 1
	}
	return 0
}

func writeJSON(output io.Writer, value any) error {
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func printUsage(output io.Writer) {
	fmt.Fprintln(output, "mido-agent\n"+
		"  [--config config.json] [--version]\n"+
		"  identity init|show --state-dir ABSOLUTE_PATH\n"+
		"  peer import --state-dir ABSOLUTE_PATH --bundle PUBLIC_BUNDLE.json\n"+
		"  peer approve --state-dir ABSOLUTE_PATH --device-id ID --fingerprint CODE\n"+
		"  peer list --state-dir ABSOLUTE_PATH\n"+
		"  peer revoke --state-dir ABSOLUTE_PATH --device-id ID\n"+
		"  session list --state-dir ABSOLUTE_PATH\n"+
		"  session approve --state-dir ABSOLUTE_PATH --config config.json --session-id ID --services ID[,ID]\n"+
		"  session reject|close --state-dir ABSOLUTE_PATH --session-id ID [--reason TEXT]\n"+
		"  mail receive --config config.json\n"+
		"  mail send-worker --config config.json  (uses the durable SMTP outbox)\n"+
		"  mail announce --config config.json --peer-device-id ID  (queue signed presence)\n"+
		"  MIDO_MAILBOX_SECRET_FILE must point to a private credential file\n\n"+
		"Identity commands never export private keys. Peer import creates a pending record;\n"+
		"approval requires an independently verified fingerprint. Mail does not approve peers.")
}

func runSession(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "session requires list, approve, reject, or close")
		return 2
	}
	action := args[0]
	switch action {
	case "list", "approve", "reject", "close":
	default:
		fmt.Fprintf(stderr, "unknown session action %q\n", action)
		return 2
	}

	flags := flag.NewFlagSet("mido-agent session "+action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	stateDir := flags.String("state-dir", "", "absolute private state directory")
	configPath := flags.String("config", "config.json", "path to validated non-secret configuration")
	sessionID := flags.String("session-id", "", "session identifier")
	services := flags.String("services", "", "comma-separated service IDs approved for this session")
	reason := flags.String("reason", "", "local rejection or close reason")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if flags.NArg() != 0 || *stateDir == "" {
		fmt.Fprintln(stderr, "session command requires --state-dir and no positional arguments")
		return 2
	}

	store, err := sessioncoord.NewStore(*stateDir)
	if err != nil {
		fmt.Fprintln(stderr, "open session store:", err)
		return 1
	}
	if action == "list" {
		if *sessionID != "" || *services != "" || *reason != "" {
			fmt.Fprintln(stderr, "session list accepts only --state-dir")
			return 2
		}
		return writeJSONResult(stdout, stderr, store.ListSessions(), "write session list")
	}
	if *sessionID == "" {
		fmt.Fprintln(stderr, "session action requires --session-id")
		return 2
	}

	var allowed []string
	var cfg config.Config
	if action == "approve" {
		if *services == "" || *reason != "" {
			fmt.Fprintln(stderr, "session approve requires --services and does not accept --reason")
			return 2
		}
		cfg, err = config.Load(*configPath)
		if err != nil {
			fmt.Fprintln(stderr, "load session approval configuration:", err)
			return 2
		}
		targets := make([]service.Target, 0, len(cfg.Security.ServiceTargets))
		for _, target := range cfg.Security.ServiceTargets {
			targets = append(targets, service.Target{ID: target.ID, Host: target.Host, Port: uint16(target.Port)})
		}
		registry, err := service.NewRegistry(targets)
		if err != nil {
			fmt.Fprintln(stderr, "load service target registry:", err)
			return 2
		}
		allowed = registry.IDs()
	} else if *services != "" {
		fmt.Fprintln(stderr, "session reject/close do not accept --services")
		return 2
	}
	coordinator, err := sessioncoord.NewCoordinator(store, allowed)
	if err != nil {
		fmt.Fprintln(stderr, "initialize session coordinator:", err)
		return 1
	}

	now := time.Now().UTC()
	switch action {
	case "approve":
		selected := strings.Split(*services, ",")
		for i := range selected {
			selected[i] = strings.TrimSpace(selected[i])
			if selected[i] == "" {
				fmt.Fprintln(stderr, "session services contain an empty ID")
				return 2
			}
		}
		record, err := coordinator.Authorize(*sessionID, selected, now)
		if err != nil {
			fmt.Fprintln(stderr, "authorize session:", err)
			return 1
		}
		notification, notifyErr := queueSessionStatus(cfg, *stateDir, record.PeerDeviceID, record.SessionID, "authorized", now)
		if notifyErr != nil {
			fmt.Fprintf(stderr, "session authorized locally; peer notification failed: %v\\n", notifyErr)
		} else {
			fmt.Fprintf(stderr, "peer notification: %s\\n", notification)
		}
		return writeJSONResult(stdout, stderr, record, "write session result")
	case "reject":
		record, err := coordinator.Reject(*sessionID, *reason, now)
		if err != nil {
			fmt.Fprintln(stderr, "reject session:", err)
			return 1
		}
		return writeJSONResult(stdout, stderr, record, "write session result")
	case "close":
		record, err := coordinator.SetState(*sessionID, sessioncoord.Closing, now)
		if err != nil {
			fmt.Fprintln(stderr, "begin session close:", err)
			return 1
		}
		record, err = coordinator.SetState(*sessionID, sessioncoord.Closed, now)
		if err != nil {
			fmt.Fprintln(stderr, "complete session close:", err)
			return 1
		}
		return writeJSONResult(stdout, stderr, record, "write session result")
	}
	return 2
}


func queueSessionStatus(cfg config.Config, stateDir, peerDeviceID, sessionID, status string, now time.Time) (string, error) {
	var recipientAddress string
	for _, peer := range cfg.Mailbox.PeerMailboxes {
		if peer.DeviceID == peerDeviceID {
			recipientAddress = peer.Address
			break
		}
	}
	if recipientAddress == "" {
		return "not-configured", nil
	}
	peers, err := trust.New(stateDir)
	if err != nil {
		return "", fmt.Errorf("open peer trust store: %w", err)
	}
	recipient, err := peers.GetTrusted(peerDeviceID)
	if err != nil {
		return "", fmt.Errorf("load trusted peer bundle: %w", err)
	}
	sender, err := identity.Load(stateDir)
	if err != nil {
		return "", fmt.Errorf("load local identity: %w", err)
	}
	queue, err := mailoutbox.New(stateDir)
	if err != nil {
		return "", fmt.Errorf("open durable outbox: %w", err)
	}
	messageID, err := outbound.EnqueueEnvelope(context.Background(), queue, sender, recipient, recipientAddress,
		"status", sessioncoord.StatusPayload{SessionID: sessionID, Status: status}, now, 5*time.Minute)
	if err != nil {
		return "", err
	}
	return "queued:" + messageID, nil
}

func writeJSONResult(stdout, stderr io.Writer, value any, operation string) int {
	if err := writeJSON(stdout, value); err != nil {
		fmt.Fprintln(stderr, operation+":", err)
		return 1
	}
	return 0
}

func runMail(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "mail requires receive, send-worker, or announce")
		return 2
	}
	if args[0] == "announce" {
		return runMailAnnounce(args[1:], stdout, stderr)
	}
	if args[0] != "receive" && args[0] != "send-worker" {
		fmt.Fprintln(stderr, "mail requires receive, send-worker, or announce")
		return 2
	}
	flags := flag.NewFlagSet("mido-agent mail receive", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", "config.json", "path to validated non-secret configuration")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "mail receive does not accept positional arguments")
		return 2
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var runErr error
	if args[0] == "receive" {
		runErr = runMailboxReceiver(ctx, *configPath)
	} else {
		runErr = runMailboxSender(ctx, *configPath, stderr)
	}
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		fmt.Fprintln(stderr, "mail worker stopped:", runErr)
		return 1
	}
	_ = stdout
	return 0
}

func runMailboxReceiver(ctx context.Context, configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	credentialPath := os.Getenv("MIDO_MAILBOX_SECRET_FILE")
	secrets, err := secretfile.New(credentialPath)
	if err != nil {
		return err
	}
	localIdentity, err := identity.Load(cfg.Runtime.StateDir)
	if err != nil {
		return fmt.Errorf("load local device identity: %w", err)
	}
	peers, err := trust.New(cfg.Runtime.StateDir)
	if err != nil {
		return fmt.Errorf("open trust store: %w", err)
	}
	replayStore, err := replay.New(cfg.Runtime.StateDir)
	if err != nil {
		return fmt.Errorf("open replay store: %w", err)
	}
	sessionStore, err := sessioncoord.NewStore(cfg.Runtime.StateDir)
	if err != nil {
		return fmt.Errorf("open session store: %w", err)
	}
	targets := make([]service.Target, 0, len(cfg.Security.ServiceTargets))
	for _, target := range cfg.Security.ServiceTargets {
		targets = append(targets, service.Target{ID: target.ID, Host: target.Host, Port: uint16(target.Port)})
	}
	registry, err := service.NewRegistry(targets)
	if err != nil {
		return fmt.Errorf("load local service registry: %w", err)
	}
	coordinator, err := sessioncoord.NewCoordinator(sessionStore, registry.IDs())
	if err != nil {
		return err
	}
	processor, err := sessioncoord.NewCoordinatorProcessor(coordinator)
	if err != nil {
		return err
	}
	handler := &ercphandler.Handler{
		Local:     localIdentity,
		Peers:     peers,
		Replay:    replayStore,
		Processor: processor,
	}
	receiver, err := mailimap.New(mailimap.Config{
		Endpoint:       cfg.Mailbox.IMAP,
		Username:       cfg.Mailbox.Address,
		AuthMode:       cfg.Mailbox.Auth,
		MaxMessageSize: cfg.Runtime.MaxMessageSize,
		PollInterval:   time.Duration(cfg.Runtime.PollMinSeconds) * time.Second,
	}, mailimap.SecretFunc(secrets.Secret))
	if err != nil {
		return fmt.Errorf("initialize IMAP receiver: %w", err)
	}
	defer receiver.Close()
	checkpoint, err := cursorstore.New(cfg.Runtime.StateDir)
	if err != nil {
		return fmt.Errorf("open IMAP cursor store: %w", err)
	}
	r := mailrunner.Runner{
		Receiver: receiver,
		Store:    checkpoint,
		Handler:  handler,
		RetryMin: time.Duration(cfg.Runtime.PollMinSeconds) * time.Second,
		RetryMax: time.Duration(cfg.Runtime.PollMaxSeconds) * time.Second,
	}
	return r.Run(ctx)
}

func runMailboxSender(ctx context.Context, configPath string, stderr io.Writer) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	credentialPath := os.Getenv("MIDO_MAILBOX_SECRET_FILE")
	secrets, err := secretfile.New(credentialPath)
	if err != nil {
		return err
	}
	sender, err := mailsmtp.New(mailsmtp.Config{
		Endpoint:       cfg.Mailbox.SMTP,
		Address:        cfg.Mailbox.Address,
		Username:       cfg.Mailbox.Address,
		AuthMode:       cfg.Mailbox.Auth,
		MaxMessageSize: cfg.Runtime.MaxMessageSize,
	}, mailsmtp.SecretFunc(secrets.Secret))
	if err != nil {
		return fmt.Errorf("initialize SMTP sender: %w", err)
	}
	queue, err := mailoutbox.New(cfg.Runtime.StateDir)
	if err != nil {
		return fmt.Errorf("open SMTP outbox: %w", err)
	}
	worker := outboxworker.Worker{
		Queue:    queue,
		Sender:   sender,
		Interval: time.Duration(cfg.Runtime.PollMinSeconds) * time.Second,
		OnError: func(err error) {
			fmt.Fprintln(stderr, "SMTP outbox delivery will retry:", err)
		},
	}
	return worker.Run(ctx)
}

func runMailAnnounce(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("mido-agent mail announce", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", "config.json", "path to validated non-secret configuration")
	peerID := flags.String("peer-device-id", "", "trusted peer DeviceID")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 || *peerID == "" {
		fmt.Fprintln(stderr, "mail announce requires --peer-device-id and no positional arguments")
		return 2
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(stderr, "configuration invalid:", err)
		return 2
	}
	peerAddress := ""
	for _, peer := range cfg.Mailbox.PeerMailboxes {
		if peer.DeviceID == *peerID {
			peerAddress = peer.Address
			break
		}
	}
	if peerAddress == "" {
		fmt.Fprintln(stderr, "peer mailbox address is not configured")
		return 1
	}
	local, err := identity.Load(cfg.Runtime.StateDir)
	if err != nil {
		fmt.Fprintln(stderr, "load local identity:", err)
		return 1
	}
	peers, err := trust.New(cfg.Runtime.StateDir)
	if err != nil {
		fmt.Fprintln(stderr, "open peer trust store:", err)
		return 1
	}
	recipient, err := peers.GetTrusted(*peerID)
	if err != nil {
		fmt.Fprintln(stderr, "peer is not locally trusted:", err)
		return 1
	}
	queue, err := mailoutbox.New(cfg.Runtime.StateDir)
	if err != nil {
		fmt.Fprintln(stderr, "open SMTP outbox:", err)
		return 1
	}
	boot := make([]byte, 16)
	if _, err := rand.Read(boot); err != nil {
		fmt.Fprintln(stderr, "generate boot identifier:", err)
		return 1
	}
	payload := sessioncoord.PresencePayload{
		Status:       "online",
		Capabilities: []string{"webrtc-datachannel"},
		BootID:       base64.RawURLEncoding.EncodeToString(boot),
	}
	messageID, err := outbound.EnqueueEnvelope(context.Background(), queue, local, recipient, peerAddress, "presence", payload, time.Now().UTC(), 5*time.Minute)
	if err != nil {
		fmt.Fprintln(stderr, "enqueue presence announcement:", err)
		return 1
	}
	if err := writeJSON(stdout, map[string]string{"message_id": messageID, "message_type": "presence", "status": "queued"}); err != nil {
		fmt.Fprintln(stderr, "write queue result:", err)
		return 1
	}
	return 0
}
