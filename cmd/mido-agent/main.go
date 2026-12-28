package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/gowebpki/jcs"

	"github.com/colinqd/mido-debian/internal/config"
	"github.com/colinqd/mido-debian/internal/identity"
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
		"  peer revoke --state-dir ABSOLUTE_PATH --device-id ID\n\n"+
		"Identity commands never export private keys. Peer import creates a pending record;\n"+
		"approval requires an independently verified fingerprint. Mail does not approve peers.")
}
