// musicdiary is a self-hosted listening diary: a ListenBrainz compatible
// scrobble server with statistics, discoveries and a web interface.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"musicdiary/internal/enrich"
	"musicdiary/internal/importer"
	"musicdiary/internal/library"
	"musicdiary/internal/server"
	"musicdiary/internal/store"
	"musicdiary/web"
)

var version = "1.0.0"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func defaultDataDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "musicdiary")
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".local", "share", "musicdiary")
	}
	return "data"
}

func usage() {
	fmt.Fprintf(os.Stderr, `musicdiary %s – your personal listening diary

Usage:
  musicdiary [flags] [serve]          run the server (default)
  musicdiary [flags] token [name]     create an API token
  musicdiary [flags] tokens           list API tokens
  musicdiary [flags] password <pw>    set the web UI password ("" disables)
  musicdiary [flags] import <file>    import a ListenBrainz/Last.fm export file

Flags:
`, version)
	flag.PrintDefaults()
	fmt.Fprint(os.Stderr, `
Environment: MD_LISTEN, MD_DATA, MD_TZ, MD_USER, MD_LASTFM_KEY, MD_FANART_KEY, MD_LIBRARY
`)
}

func main() {
	listen := flag.String("listen", env("MD_LISTEN", ":8420"), "listen address")
	dataDir := flag.String("data", env("MD_DATA", defaultDataDir()), "data directory (database and image cache)")
	tz := flag.String("tz", env("MD_TZ", ""), "time zone for statistics (default: setting or system)")
	flag.Usage = usage
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("musicdiary: ")

	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(filepath.Join(*dataDir, "musicdiary.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	// Seed settings from the environment.
	for k, e := range map[string]string{"username": "MD_USER", "lastfm_key": "MD_LASTFM_KEY", "fanart_key": "MD_FANART_KEY", "library_paths": "MD_LIBRARY"} {
		if v := os.Getenv(e); v != "" && st.Setting(k) == "" {
			if k == "library_paths" {
				// a PATH-style list, the setting is one folder per line
				v = strings.Join(filepath.SplitList(v), "\n")
			}
			st.SetSetting(k, v)
		}
	}
	if *tz != "" {
		st.SetSetting("timezone", *tz)
	}
	if name := st.Setting("timezone"); name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			st.SetLocation(loc)
		} else {
			log.Printf("unknown time zone %q, using system time zone", name)
		}
	}

	args := flag.Args()
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		serve(st, *listen, *dataDir)
	case "token":
		name := "cli"
		if len(args) > 1 {
			name = args[1]
		}
		tok, err := st.CreateToken(name)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(tok)
	case "tokens":
		ts, _ := st.Tokens()
		for _, t := range ts {
			fmt.Printf("%s  %s\n", t.Token, t.Name)
		}
	case "password":
		if len(args) < 2 {
			log.Fatal("usage: musicdiary password <password>")
		}
		hash := ""
		if args[1] != "" {
			hash = server.HashPassword(args[1])
		}
		if err := st.SetSetting("password_hash", hash); err != nil {
			log.Fatal(err)
		}
		fmt.Println("password updated")
	case "import":
		if len(args) < 2 {
			log.Fatal("usage: musicdiary import <file>")
		}
		importCLI(st, args[1], *dataDir)
	default:
		usage()
		os.Exit(2)
	}
}

func serve(st *store.Store, listen, dataDir string) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st.MarkInterruptedJobs()
	if ts, _ := st.Tokens(); len(ts) == 0 {
		tok, err := st.CreateToken("default")
		if err == nil {
			log.Printf("created API token for scrobblers: %s", tok)
		}
	}
	enr := enrich.New(st, filepath.Join(dataDir, "images"))
	go enr.Run(ctx)
	lib := library.New(st, filepath.Join(dataDir, "images"))
	albumPath := func(id int64) string { return enr.ImagePath("album", id, "") }
	imp := importer.NewManager(st, func() {
		enr.Wake()
		if len(lib.Roots()) > 0 {
			go lib.Apply(ctx, albumPath)
		}
	})
	enr.LibraryCover = lib.ApplyCover
	libRun := func() {
		if err := lib.Run(ctx, albumPath); err != nil && ctx.Err() == nil {
			log.Printf("library: %v", err)
		}
	}
	go func() {
		// scan at startup and then daily
		for {
			if len(lib.Roots()) > 0 {
				libRun()
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(24 * time.Hour):
			}
		}
	}()

	static, _ := fs.Sub(web.FS, "static")
	srv := &http.Server{
		Addr:              listen,
		Handler:           server.New(st, enr, imp, lib, libRun, static, version, filepath.Join(dataDir, "tmp")),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	n, _ := st.ListenCount(ctx)
	log.Printf("listening on %s (%d listens, data in %s)", listen, n, dataDir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func importCLI(st *store.Store, path, dataDir string) {
	done := make(chan struct{})
	imp := importer.NewManager(st, func() { close(done) })
	// copy, since the importer removes the file afterwards
	tmp := filepath.Join(dataDir, "tmp")
	os.MkdirAll(tmp, 0o755)
	src, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	cp := filepath.Join(tmp, "cli-import-"+store.RandomHex(4))
	if err := os.WriteFile(cp, src, 0o600); err != nil {
		log.Fatal(err)
	}
	id, err := imp.StartFile(cp, filepath.Base(path))
	if err != nil {
		log.Fatal(err)
	}
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-done:
			jobs, _ := st.Jobs(5)
			for _, j := range jobs {
				if j.ID == id {
					fmt.Printf("%s: %s\n", j.Status, j.Message)
				}
			}
			return
		case <-t.C:
			jobs, _ := st.Jobs(5)
			for _, j := range jobs {
				if j.ID == id {
					fmt.Printf("\r%d imported, %d skipped, %d loved  ", j.Imported, j.Skipped, j.Loved)
				}
			}
		}
	}
}
