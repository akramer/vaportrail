package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"vaportrail/internal/config"
	"vaportrail/internal/db"
	"vaportrail/internal/scheduler"
	"vaportrail/internal/web"
)

func main() {
	cfg := config.Load()
	log.Printf("Starting VaporTrail on port %d...", cfg.HTTPPort)
	log.Printf("Using database at %s", cfg.DBPath)

	dbConn, err := db.New(cfg.DBPath)
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}
	log.Println("Database initialized successfully")
	defer dbConn.Close()

	sched := scheduler.New(dbConn)

	// Add a sample target if none exist
	if err := ensureSampleTarget(dbConn); err != nil {
		log.Printf("Failed to ensure sample target: %v", err)
	}

	if err := sched.Start(); err != nil {
		log.Fatalf("Failed to start scheduler: %v", err)
	}

	// Start Web Server
	ws := web.New(cfg, dbConn, sched)
	go func() {
		if err := ws.Start(); err != nil {
			log.Fatalf("Web server failed: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("Received %s, shutting down...", sig)
	sched.Stop()
}

func ensureSampleTarget(dbConn db.Store) error {
	targets, err := dbConn.GetTargets()
	if err != nil {
		return fmt.Errorf("failed to get targets: %w", err)
	}
	if len(targets) > 0 {
		return nil
	}

	log.Println("Adding sample target: Google")
	_, err = dbConn.AddTarget(&db.Target{
		Name:              "Google",
		Address:           "google.com",
		ProbeType:         "ping",
		ProbeConfig:       "",
		RetentionPolicies: scheduler.DefaultPoliciesJSON(),
	})
	if err != nil {
		return fmt.Errorf("failed to add sample target: %w", err)
	}
	return nil
}
