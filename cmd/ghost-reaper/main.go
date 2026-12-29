// Ghost Reaper single-binary dashboard & shared SQLite memory server with system tray.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"ghost-reaper/internal/alerts"
	"ghost-reaper/internal/collector"
	"ghost-reaper/internal/db"
	"ghost-reaper/internal/runner"
	"ghost-reaper/internal/server"
	"ghost-reaper/internal/tray"
	"ghost-reaper/internal/updater"
)

// version is overridden at build time via -ldflags "-X main.version=vX.Y.Z".
var version = "dev"

func defaultDBPath() string {
	// Prefer local ./data/memory.db if running inside a workspace; otherwise OS user config/data dir.
	if cwd, err := os.Getwd(); err == nil {
		if _, err := os.Stat(filepath.Join(cwd, "AGENTS.md")); err == nil {
			return filepath.Join(cwd, "data", "memory.db")
		}
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "ghost-reaper", "memory.db")
	}
	return filepath.Join("data", "memory.db")
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version", "-version":
			fmt.Println(version)
			os.Exit(0)
		case "remember":
			os.Exit(runRemember(os.Args[2:]))
		case "recall":
			os.Exit(runRecall(os.Args[2:]))
		case "backup":
			os.Exit(runBackup(os.Args[2:]))
		case "serve":
			os.Exit(runServe(os.Args[2:]))
		case "_wine-cli":
			os.Exit(runWineCLI(os.Args[2:], os.Stderr))
		}
	}
	os.Exit(runServe(os.Args[1:]))
}

func validateLoopbackHost(host string) error {
	clean := strings.TrimSpace(host)
	clean = strings.TrimPrefix(clean, "[")
	clean = strings.TrimSuffix(clean, "]")
	if clean == "" {
		return fmt.Errorf("bind host cannot be empty; use 127.0.0.1, ::1, or localhost")
	}
	if strings.EqualFold(clean, "localhost") {
		return nil
	}
	ip := net.ParseIP(clean)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("refusing non-loopback bind host %q: Ghost Reaper only supports loopback addresses (127.0.0.1, ::1, localhost) without authentication", host)
	}
	return nil
}

func defaultEVEServer() string {
	if srv := strings.ToLower(strings.TrimSpace(os.Getenv("EVE_FRONTIER_SERVER"))); srv != "" {
		return srv
	}
	return "stillness"
}

func buildRunnerEVEEnv(effectiveServer, cliPath, effectiveProgram string, exportCLI bool) []string {
	var env []string
	if srv := strings.ToLower(strings.TrimSpace(effectiveServer)); srv != "" {
		env = append(env, "EVE_FRONTIER_SERVER="+srv)
	}
	if exportCLI && strings.TrimSpace(cliPath) != "" {
		cleaned := strings.TrimSpace(cliPath)
		env = append(env, "GHOSTPROTOCOL_CLI="+cleaned, "ARMYOFONE_CLI="+cleaned)
	}
	if prog := strings.TrimSpace(effectiveProgram); prog != "" {
		env = append(env, "GHOSTPROTOCOL_PROGRAM="+prog, "ARMYOFONE_PROGRAM="+prog)
	}
	return env
}

func buildEffectiveMCPServers(
	store *db.MemoryDB,
	col *collector.Collector,
	cliPath, eveServer, explicitProgram, charName string,
	managedArsenal *runner.MCPServerConfig,
) ([]runner.MCPServerConfig, error) {
	list, err := store.ListMCPServers(false)
	if err != nil {
		return nil, err
	}
	hasUserEVEMCP := false
	hasUserArsenalMCP := false
	out := make([]runner.MCPServerConfig, 0, len(list)+2)
	for _, s := range list {
		trimmedName := strings.TrimSpace(s.Name)
		if strings.EqualFold(trimmedName, runner.ManagedEVEMCPName) {
			hasUserEVEMCP = true
		}
		if strings.EqualFold(trimmedName, runner.ManagedArsenalMCPName) {
			hasUserArsenalMCP = true
		}
		if !s.Enabled {
			continue
		}
		out = append(out, runner.MCPServerConfig{
			Name:        s.Name,
			Transport:   s.Transport,
			Command:     s.Command,
			Args:        s.Args,
			Cwd:         s.Cwd,
			URL:         s.URL,
			Env:         s.Env,
			Headers:     s.Headers,
			Description: s.Description,
		})
	}
	if !hasUserEVEMCP && strings.TrimSpace(cliPath) != "" {
		prog := ""
		if col != nil {
			prog = col.ProgramForCharacter(charName)
		} else {
			prog = collector.ResolveProgramForCharacter(store, explicitProgram, charName)
		}
		if managed, ok := runner.BuildManagedEVEMCPServer(cliPath, prog, eveServer, charName); ok {
			out = append([]runner.MCPServerConfig{managed}, out...)
		}
	}
	if !hasUserArsenalMCP && managedArsenal != nil {
		out = append(out, *managedArsenal)
	}
	return out, nil
}

func runServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	host := fs.String("host", "127.0.0.1", "Bind host (loopback only: 127.0.0.1, ::1, or localhost)")
	port := fs.Int("port", 8787, "Bind port")
	dbPath := fs.String("db", defaultDBPath(), "Path to shared SQLite memory database")
	eveServer := fs.String("server", defaultEVEServer(), "EVE Frontier server (stillness|liminality)")
	cliPath := fs.String("cli", "", "Optional explicit path to ghostprotocol/armyofone/swarm binary")
	program := fs.String("program", "", "Optional Ghost Protocol / ARMY OF ONE paired program name")
	pollInterval := fs.Float64("poll-interval", 5.0, "Seconds between live telemetry polls")
	collectorTransport := fs.String("collector-transport", os.Getenv("GHOST_REAPER_COLLECTOR_TRANSPORT"), "Collector transport mode (auto|mcp|cli)")
	noCollector := fs.Bool("no-collector", false, "Disable live Ghost Protocol telemetry polling")
	noUpdateCheck := fs.Bool("no-update-check", false, "Disable periodic GitHub release update checks")
	noTray := fs.Bool("no-tray", false, "Run headless without system tray icon")
	noOpen := fs.Bool("no-open", false, "Do not auto-open the dashboard in the browser on startup")
	_ = fs.Parse(args)

	if err := validateLoopbackHost(*host); err != nil {
		log.Fatalf("%v", err)
	}

	store, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("open sqlite db: %v", err)
	}
	defer store.Close()

	broker := server.NewBroker()
	launchCLI, cleanupLaunchers := newWineLauncher()
	defer cleanupLaunchers()
	resolveCLI := func(server string) collector.ResolvedCLI {
		info := collector.ResolveCLIInfoForPath(*cliPath, server)
		path, err := launchCLI(info)
		if err != nil {
			log.Printf("prepare Ghost Protocol Wine launcher: %v", err)
			info.Exists = false
		}
		info.Path = path
		return info
	}
	cliInfo := resolveCLI(*eveServer)
	resolvedCLI := cliInfo.Path
	effectiveServer := cliInfo.Server
	if effectiveServer == "" {
		effectiveServer = defaultEVEServer()
	}
	exportCLI := *cliPath != "" || cliInfo.Exists || cliInfo.Explicit
	effectiveProgram := strings.TrimSpace(*program)
	if effectiveProgram == "" {
		effectiveProgram = strings.TrimSpace(os.Getenv("GHOSTPROTOCOL_PROGRAM"))
	}
	if effectiveProgram == "" {
		effectiveProgram = strings.TrimSpace(os.Getenv("ARMYOFONE_PROGRAM"))
	}

	var col *collector.Collector
	if !*noCollector {
		col = collector.New(
			store,
			resolvedCLI,
			effectiveProgram,
			time.Duration(*pollInterval*float64(time.Second)),
			broker.Publish,
		)
		col.SetServer(effectiveServer)
		col.SetTransportMode(*collectorTransport)
		col.SetCLIResolver(func(server string) (collector.ResolvedCLI, bool) {
			info := resolveCLI(server)
			return info, info.Exists
		})
	}

	defaultCwd, _ := os.Getwd()
	logDir := filepath.Join(filepath.Dir(store.Path), "run-logs")
	runnerMgr := runner.NewManager(defaultCwd, logDir, broker.Publish)
	runnerMgr.SetExtraEnv(buildRunnerEVEEnv(effectiveServer, resolvedCLI, effectiveProgram, exportCLI))

	reflexRunner := alerts.NewDefaultReflexRunner(resolvedCLI, effectiveProgram, defaultCwd)
	alertEngine := alerts.NewEngine(alerts.EngineConfig{
		DB:           store,
		Publish:      broker.Publish,
		HasActiveRun: runnerMgr.ActiveRunForCharacter,
		Reflex: func(ctx context.Context, req alerts.ReflexRequest) alerts.ReflexResult {
			if col != nil {
				if path := col.CLIPath(); path != resolvedCLI {
					return alerts.NewDefaultReflexRunner(path, effectiveProgram, defaultCwd).Run(ctx, req)
				}
			}
			return reflexRunner.Run(ctx, req)
		},
		Steer: func(req alerts.SteerDispatch) error {
			_, err := runnerMgr.SteerCharacter(runner.SteerRequest{
				CharacterName: req.CharacterName,
				HighestTier:   req.HighestTier,
				Summary:       req.Summary,
				Prompt:        req.Prompt,
				RunReflex:     req.RunReflex,
			})
			return err
		},
	})
	if col != nil {
		col.SetAlertHooks(alertEngine.HandleSnapshot, alertEngine.HandleLiveEvent)
		runnerMgr.SetClientConnectedCheck(func(charName string) bool {
			chars, err := store.ListCharacters()
			if err != nil {
				return true
			}
			target := strings.TrimSpace(charName)
			for _, ch := range chars {
				name, _ := ch["character_name"].(string)
				if strings.EqualFold(strings.TrimSpace(name), target) {
					conn, _ := ch["connected"].(bool)
					return conn
				}
			}
			return true
		})
	}
	runnerMgr.SetTokenUsageCallback(func(rec runner.TokenUsageRecord) {
		if _, err := store.RecordTokenUsage(db.TokenUsageInput{
			RunID:          rec.RunID,
			RunnerID:       rec.RunnerID,
			CharacterName:  rec.CharacterName,
			Model:          rec.Model,
			ThinkingLevel:  rec.ThinkingLevel,
			TokensIn:       rec.TokensIn,
			TokensOut:      rec.TokensOut,
			TokensCached:   rec.TokensCached,
			TokensThinking: rec.TokensThinking,
			Turns:          rec.Turns,
		}); err == nil {
			broker.Publish(map[string]any{
				"type":      "statistics_update",
				"kind":      "token_usage",
				"run_id":    rec.RunID,
				"runner_id": rec.RunnerID,
			})
		}
	})
	srv := server.New(store, col, broker, runnerMgr)
	if err := srv.ConfigureArsenal(os.Getenv("GHOST_REAPER_ARSENAL_ORIGIN"), defaultCwd); err != nil {
		log.Printf("Skills unavailable: %v", err)
	}
	runnerMgr.SetCharacterMCPServersProvider(func(charName string) ([]runner.MCPServerConfig, error) {
		activeCLI := ""
		if col != nil {
			if p := strings.TrimSpace(col.CLIPath()); p != "" {
				if st, err := os.Stat(p); err == nil && !st.IsDir() {
					activeCLI = p
				}
			}
		}
		if activeCLI == "" && exportCLI {
			activeCLI = resolvedCLI
		}
		if activeCLI == "" {
			info := resolveCLI(effectiveServer)
			if info.Exists {
				activeCLI = info.Path
			}
		}
		var managedArsenal *runner.MCPServerConfig
		if cfg, ok := srv.ManagedArsenalMCPConfig(); ok {
			managedArsenal = &cfg
		}
		return buildEffectiveMCPServers(store, col, activeCLI, collector.InferServerFromCLIPath(activeCLI, effectiveServer), effectiveProgram, charName, managedArsenal)
	})

	upd := updater.New(updater.Config{
		CurrentVersion: version,
		RepoURL:        updater.DefaultRepoURL,
		Interval:       updater.DefaultCheckInterval,
		Enabled:        !*noUpdateCheck,
		Publish:        broker.Publish,
	})
	if !*noUpdateCheck {
		upd.Start()
		defer upd.Stop()
	}

	srv.SetAlerts(alertEngine)
	srv.SetVersion(version)
	srv.SetUpdater(upd)
	srv.SetEVEConfig(effectiveServer, resolvedCLI)
	srv.SetEVEProgram(effectiveProgram, exportCLI)
	if col != nil {
		col.SetOnCLIDetected(func(detectedSrv, detectedPath string) {
			if strings.TrimSpace(detectedPath) == "" {
				return
			}
			srvToUse := effectiveServer
			if strings.TrimSpace(detectedSrv) != "" {
				srvToUse = detectedSrv
			}
			srv.SetEVEConfig(srvToUse, detectedPath)
			srv.SetEVEProgram(effectiveProgram, true)
			runnerMgr.SetExtraEnv(buildRunnerEVEEnv(srvToUse, detectedPath, effectiveProgram, true))
		})
		col.Start()
		defer col.Stop()
	}
	cleanHost := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(*host), "["), "]")
	addr := net.JoinHostPort(cleanHost, strconv.Itoa(*port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
		srv.SetAllowedPort(tcpAddr.Port)
	}
	srv.SetListenAddr(ln.Addr().String())
	httpSrv := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	url := fmt.Sprintf("http://%s", ln.Addr().String())
	log.Printf("Ghost Reaper Dashboard running at %s", url)
	log.Printf("Shared SQLite memory: %s", store.Path)
	if !*noCollector {
		if cliInfo.RequestedServer != "" && effectiveServer != cliInfo.RequestedServer {
			log.Printf("Ghost Protocol CLI: %s (server=%s, fallback from requested %s)", resolvedCLI, effectiveServer, cliInfo.RequestedServer)
		} else {
			log.Printf("Ghost Protocol CLI: %s (server=%s)", resolvedCLI, effectiveServer)
		}
	} else {
		log.Printf("EVE Frontier server: %s (CLI: %s)", effectiveServer, resolvedCLI)
	}

	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("http server error: %v", err)
		}
	}()

	if !*noOpen {
		_ = tray.OpenBrowser(url)
	}

	var shutdownOnce sync.Once
	shutdown := func() {
		shutdownOnce.Do(func() {
			totalStart := time.Now()
			log.Printf("Shutting down Ghost Reaper...")

			runShutdownStep(log.Printf, "active agent runs to stop", 2*time.Second, func() {
				runnerMgr.StopAll()
			})

			runShutdownStep(log.Printf, "HTTP server and SSE streams to close", 2*time.Second, func() {
				broker.Close()
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				if err := httpSrv.Shutdown(ctx); err != nil {
					log.Printf("HTTP server graceful shutdown incomplete (%v); forcing close...", err)
					_ = httpSrv.Close()
				}
			})

			runShutdownStep(log.Printf, "release update checker to stop", 2*time.Second, func() {
				upd.Stop()
			})

			if col != nil {
				runShutdownStep(log.Printf, "telemetry collector to stop", 2*time.Second, func() {
					col.Stop()
				})
			}

			runShutdownStep(log.Printf, "SQLite database to close", 2*time.Second, func() {
				if err := store.Close(); err != nil {
					log.Printf("SQLite close warning: %v", err)
				}
			})

			log.Printf("Ghost Reaper shutdown complete (%s).", time.Since(totalStart).Round(time.Millisecond))
		})
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	if *noTray {
		sig := <-sigCh
		log.Printf("Received signal (%v); starting graceful shutdown (press Ctrl+C again to force exit)...", sig)
		go func() {
			sig2 := <-sigCh
			log.Printf("Received second signal (%v); forcing immediate exit.", sig2)
			os.Exit(130)
		}()
		shutdown()
		return 0
	}

	go func() {
		sig := <-sigCh
		log.Printf("Received signal (%v); requesting tray shutdown (press Ctrl+C again to force exit)...", sig)
		tray.Quit()
		sig2 := <-sigCh
		log.Printf("Received second signal (%v); forcing immediate exit.", sig2)
		os.Exit(130)
	}()

	tray.Run(tray.Callbacks{
		DashboardURL: url,
		RepoURL:      updater.DefaultRepoURL,
		OnPollNow: func() {
			if col != nil {
				col.PollNow()
			}
		},
		OnCheckUpdates: func() {
			if upd.Enabled() {
				upd.CheckNow(context.Background())
			}
		},
		OnQuit: shutdown,
	})
	return 0
}

func runShutdownStep(logf func(string, ...any), label string, heartbeat time.Duration, fn func()) {
	start := time.Now()
	logf("Waiting for %s...", label)

	var (
		stopCh chan struct{}
		doneCh chan struct{}
	)
	if heartbeat > 0 {
		stopCh = make(chan struct{})
		doneCh = make(chan struct{})
		go func() {
			defer close(doneCh)
			ticker := time.NewTicker(heartbeat)
			defer ticker.Stop()
			for {
				select {
				case <-stopCh:
					return
				case <-ticker.C:
					logf("Still waiting for %s (%s)...", label, time.Since(start).Round(time.Millisecond))
				}
			}
		}()
	}

	fn()

	if stopCh != nil {
		close(stopCh)
		<-doneCh
	}
	logf("Done: %s (%s)", label, time.Since(start).Round(time.Millisecond))
}

func runRemember(args []string) int {
	fs := flag.NewFlagSet("remember", flag.ExitOnError)
	dbPath := fs.String("db", defaultDBPath(), "Path to shared SQLite memory database")
	category := fs.String("category", "fact", "intel|threat|infrastructure|goal|fact|incident|note")
	key := fs.String("key", "", "Optional unique key for upsert")
	sysID := fs.String("system-id", "", "Solar system ID")
	sysName := fs.String("system-name", "", "Solar system name")
	character := fs.String("character", "shared", "Character name or 'shared'")
	tags := fs.String("tags", "", "Comma-separated tags")
	confidence := fs.String("confidence", "observed", "observed|inferred|operator")
	_ = fs.Parse(args)

	if fs.NArg() < 2 {
		fmt.Fprintln(os.Stderr, "Usage: ghost-reaper remember [flags] <title> <content>")
		return 2
	}
	store, err := db.Open(*dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	defer store.Close()

	opt := func(s string) *string {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		return &s
	}
	var tagList []string
	for _, t := range strings.Split(*tags, ",") {
		if s := strings.TrimSpace(t); s != "" {
			tagList = append(tagList, s)
		}
	}

	item, err := store.CreateMemory(db.MemoryInput{
		Title:           fs.Arg(0),
		Content:         fs.Arg(1),
		Category:        *category,
		Key:             opt(*key),
		SolarSystemID:   opt(*sysID),
		SolarSystemName: opt(*sysName),
		CharacterName:   opt(*character),
		Tags:            tagList,
		Confidence:      *confidence,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(item)
	return 0
}

func runRecall(args []string) int {
	fs := flag.NewFlagSet("recall", flag.ExitOnError)
	dbPath := fs.String("db", defaultDBPath(), "Path to shared SQLite memory database")
	query := fs.String("query", "", "Substring search")
	category := fs.String("category", "", "Filter by category")
	character := fs.String("character", "", "Filter by character")
	sysID := fs.String("system-id", "", "Filter by solar system ID")
	limit := fs.Int("limit", 50, "Max results")
	_ = fs.Parse(args)

	store, err := db.Open(*dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	defer store.Close()

	items, err := store.ListMemories(*query, *category, *character, *sysID, *limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(items)
	return 0
}

func runBackup(args []string) int {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	dbPath := fs.String("db", defaultDBPath(), "Path to source SQLite memory database")
	overwrite := fs.Bool("overwrite", false, "Overwrite destination file if it already exists")
	_ = fs.Parse(args)

	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "Usage: ghost-reaper backup [--db PATH] [--overwrite] <dest-path>")
		return 2
	}
	dest := fs.Arg(0)

	store, err := db.Open(*dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	defer store.Close()

	if err := store.Backup(dest, *overwrite); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	absDest, err := filepath.Abs(dest)
	if err != nil {
		absDest = dest
	}
	fmt.Printf("Backup written to %s\n", absDest)
	return 0
}
