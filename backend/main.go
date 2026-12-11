package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"xjtu-venue-genius/internal/api"
	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/engine"
	"xjtu-venue-genius/internal/session"
	"xjtu-venue-genius/internal/vault"
	"xjtu-venue-genius/internal/venue"
)

const appVersion = "1.2.4"

func setupLogging(dir string) io.Closer {
	path := filepath.Join(dir, "xjtu-venue-genius.log")
	w, err := newRotatingLogWriter(path, defaultLogMaxBytes)
	if err != nil {
		return nil
	}
	log.SetOutput(io.MultiWriter(os.Stderr, w))
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)
	fmt.Fprintf(os.Stderr, "Log file: %s\n", path)
	return w
}

func writePortFile(dir, port string) {
	_ = os.MkdirAll(dir, 0700)
	path := filepath.Join(dir, "port")
	if err := os.WriteFile(path, []byte(port), 0600); err != nil {
		log.Printf("[main] failed to write port file: %v", err)
	}
}

func findAvailablePort(preferred string) string {
	p, err := strconv.Atoi(preferred)
	if err != nil {
		p = 18722
	}
	for i := 0; i < 100; i++ {
		port := strconv.Itoa(p + i)
		ln, err := net.Listen("tcp", "127.0.0.1:"+port)
		if err == nil {
			_ = ln.Close()
			return port
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("[main] no available port: %v", err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

func main() {
	cfgDir := config.Dir()
	if logFile := setupLogging(cfgDir); logFile != nil {
		defer logFile.Close()
	}
	log.Printf("[main] starting XJTU Venue Genius backend v%s (configDir=%s)", appVersion, cfgDir)

	store, err := config.Load(cfgDir)
	if err != nil {
		log.Fatalf("[main] failed to load config: %v", err)
	}

	vaultStore := vault.NewStore(cfgDir)
	mgr := session.NewManager(cfgDir)
	if err := mgr.LoadCookies(); err != nil {
		log.Printf("[main] load cookies warning: %v", err)
	}
	if creds, err := vaultStore.Load(); err == nil && creds.Account != "" && creds.LoginPassword != "" {
		mgr.SetCredentials(creds.Account, creds.LoginPassword)
	}

	authSvc := auth.NewService(mgr, session.VenueBaseURL)
	venueClient := venue.NewClient(mgr, authSvc, session.VenueBaseURL)
	broadcaster := engine.NewBroadcaster()
	eng := engine.New(store, mgr, authSvc, venueClient, broadcaster, nil)
	eng.SetVault(vaultStore)
	if err := venueClient.EnableMetadataCache(cfgDir); err != nil {
		log.Printf("[main] venue metadata cache: %v", err)
	}
	venueClient.SetMetadataRefreshAllowed(eng.MetadataRefreshAllowed)
	metadataCtx, cancelMetadata := context.WithCancel(context.Background())
	defer cancelMetadata()
	metadataTicker := time.NewTicker(30 * time.Second)
	defer metadataTicker.Stop()
	go runMetadataRefresh(metadataCtx, metadataTicker.C, func() bool { return mgr.IsLoggedIn() && eng.MetadataRefreshAllowed() }, venueClient.RefreshMetadataIfDue)

	router := api.NewRouter(api.RouterDeps{
		Store:       store,
		Vault:       vaultStore,
		Session:     mgr,
		Auth:        authSvc,
		Venue:       venueClient,
		Engine:      eng,
		Broadcaster: broadcaster,
		Version:     appVersion,
		MockMode:    false,
	})

	preferred := os.Getenv("PORT")
	if preferred == "" {
		preferred = "18722"
	}
	port := findAvailablePort(preferred)
	writePortFile(cfgDir, port)

	addr := "127.0.0.1:" + port
	fmt.Printf("PORT=%s\n", port)
	fmt.Printf("XJTU Venue Genius backend listening on http://%s\n", addr)
	log.Printf("[main] listening on http://%s", addr)

	log.Fatal(http.ListenAndServe(addr, router))
}
