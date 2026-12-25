package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/colinqd/mido-debian/internal/config"
)

var version = "dev"

func main() {
	configPath := flag.String("config", "config.json", "path to non-secret JSON configuration")
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration invalid:", err)
		os.Exit(2)
	}

	fmt.Printf("configuration valid; device=%q; mailbox_auth=%s; state_dir=%q\n",
		cfg.Device.Label, cfg.Mailbox.Auth, cfg.Runtime.StateDir)
	fmt.Println("mailbox transport is not enabled in this scaffold")
}
