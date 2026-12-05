package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"procloud.io/procloud/internal/database/sqlite"
	"procloud.io/procloud/pkg/podman"
)

var (
	Version   = "1.1.0"
	GitCommit = "HEAD"
	BuildDate = "unknown"
)

func main() {
	port := flag.Int("port", 8080, "HTTP server listening port (0 to disable plain HTTP)")
	tlsEnabled := flag.Bool("tls", true, "Enable HTTPS/TLS listener for ProCloud Control Plane")
	tlsPort := flag.Int("tls-port", 8443, "HTTPS TLS listening port")
	tlsCert := flag.String("tls-cert", "", "Path to TLS server certificate PEM (auto-generated if omitted)")
	tlsKey := flag.String("tls-key", "", "Path to TLS server private key PEM (auto-generated if omitted)")
	tlsRedirect := flag.Bool("tls-redirect", false, "Redirect plain HTTP traffic on -port to HTTPS (-tls-port)")
	dbPath := flag.String("db", "procloud.db", "SQLite database path")
	useMockRuntime := flag.Bool("mock", false, "Use in-memory mock container runtime")
	showVersion := flag.Bool("version", false, "Print ProCloud version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("ProCloud %s (commit: %s, built: %s)\n", Version, GitCommit, BuildDate)
		os.Exit(0)
	}

	log.Printf("==========================================================")
	log.Printf(" ⚡ ProCloud Control Plane v%s — Single Node SQLite-First", Version)
	log.Printf("==========================================================")

	// 1. Initialise SQLite with WAL Mode per specification
	dbCfg := sqlite.DefaultConfig(*dbPath)
	db, err := sqlite.Open(dbCfg)
	if err != nil {
		log.Fatalf("Fatal: failed to initialise SQLite database: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	status, err := db.Status(ctx)
	if err == nil {
		log.Printf("[Database] Mode: %s | ForeignKeys: %v | Synchronous: %s | BusyTimeout: %dms",
			status.Mode, status.ForeignKeys, status.Synchronous, status.BusyTimeoutMs)
	}

	// 2. Initialise Container Runtime
	var runtime podman.ContainerRuntime
	if *useMockRuntime {
		log.Printf("[Runtime] Using mock container runtime")
		runtime = podman.NewMockRuntime()
	} else {
		cli, err := podman.NewPodmanCLI()
		if err != nil {
			log.Printf("[Runtime] Podman binary not detected, falling back to mock runtime: %v", err)
			runtime = podman.NewMockRuntime()
		} else {
			log.Printf("[Runtime] Podman CLI connected")
			runtime = cli
		}
	}

	repo := sqlite.NewRepository(db)
	server := NewServer(db, repo, runtime)

	// 3. Register local compute node
	node, err := server.computeSvc.RegisterLocalHost(ctx)
	if err == nil {
		log.Printf("[Compute] Primary node registered: %s (%s, %s, Podman %s)",
			node.Hostname, node.Arch, node.OS, node.PodmanVersion)
	}

	// 4. Start background engines (WAL monitor, job queue)
	server.monitoringSvc.Start(ctx)
	defer server.monitoringSvc.Stop()

	if err := server.jobEngine.Start(ctx); err != nil {
		log.Printf("[Job Engine] Warning: failed starting job queue: %v", err)
	}
	defer server.jobEngine.Stop()

	if err := server.cronSvc.Start(ctx); err != nil {
		log.Printf("[Cron Service] Warning: failed starting scheduler: %v", err)
	}
	defer server.cronSvc.Stop()

	// 5. Start HTTPS (TLS) & HTTP servers
	var httpServer *http.Server
	var httpsServer *http.Server

	if *tlsEnabled && *tlsPort > 0 {
		certPath, keyPath, err := ensureServerTLSCertificate(*tlsCert, *tlsKey, *dbPath)
		if err != nil {
			log.Fatalf("Fatal: failed configuring HTTPS TLS certificate: %v", err)
		}
		tlsCfg, err := buildServerTLSConfig(certPath, keyPath)
		if err != nil {
			log.Fatalf("Fatal: failed loading HTTPS TLS config: %v", err)
		}
		server.SetTLSStatus(true, *tlsPort, certPath)

		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", *tlsPort))
		if err != nil {
			log.Fatalf("HTTPS server listen error on :%d: %v", *tlsPort, err)
		}
		tlsLn := tls.NewListener(ln, tlsCfg)
		httpsServer = &http.Server{
			Addr:         fmt.Sprintf(":%d", *tlsPort),
			Handler:      server,
			TLSConfig:    tlsCfg,
			ReadTimeout:  30 * time.Second,
			WriteTimeout: 60 * time.Second,
		}
		go func() {
			log.Printf("[Server] HTTPS/TLS enabled (cert: %s)", certPath)
			log.Printf("[Server] Listening on https://0.0.0.0:%d", *tlsPort)
			log.Printf("[Server] Secure Web Console available at https://localhost:%d", *tlsPort)
			if err := httpsServer.Serve(tlsLn); err != nil && err != http.ErrServerClosed {
				log.Fatalf("HTTPS server error: %v", err)
			}
		}()
	}

	if *port > 0 {
		var httpHandler http.Handler = server
		if *tlsEnabled && *tlsRedirect && *tlsPort > 0 {
			httpHandler = httpsRedirectHandler(*tlsPort)
		}
		httpServer = &http.Server{
			Addr:         fmt.Sprintf(":%d", *port),
			Handler:      httpHandler,
			ReadTimeout:  30 * time.Second,
			WriteTimeout: 60 * time.Second,
		}
		go func() {
			if *tlsEnabled && *tlsRedirect && *tlsPort > 0 {
				log.Printf("[Server] HTTP -> HTTPS redirect active on http://0.0.0.0:%d -> https://localhost:%d", *port, *tlsPort)
			} else {
				log.Printf("[Server] Listening on http://0.0.0.0:%d", *port)
				log.Printf("[Server] Web Console available at http://localhost:%d", *port)
			}
			if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Fatalf("HTTP server error: %v", err)
			}
		}()
	}

	if httpServer == nil && httpsServer == nil {
		log.Fatalf("Fatal: both HTTP (-port) and HTTPS (-tls) listeners are disabled")
	}

	// Graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	log.Printf("[Shutdown] Gracefully shutting down ProCloud...")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if httpsServer != nil {
		_ = httpsServer.Shutdown(shutdownCtx)
	}
	if httpServer != nil {
		_ = httpServer.Shutdown(shutdownCtx)
	}
	server.lbSvc.StopAllProxies()
	log.Printf("[Shutdown] ProCloud control plane stopped cleanly.")
}
