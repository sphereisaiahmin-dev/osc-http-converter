package main

import (
	"flag"
	"log"
)

func main() {
	var configPath string
	flag.StringVar(&configPath, "config", "config.yaml", "path to configuration file")
	flag.Parse()

	cfg, err := LoadConfig(configPath)
	if err != nil {
		log.Fatalf("failed to load configuration: %v", err)
	}

	if err := Run(cfg); err != nil {
		log.Fatalf("error running server: %v", err)
	}
}
