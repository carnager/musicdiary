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

	"musicdiary/internal/backup"
	"musicdiary/internal/enrich"
	"musicdiary/internal/importer"
	"musicdiary/internal/relay"
	"musicdiary/internal/server"
	"musicdiary/internal/store"
	"musicdiary/web"
)

var version = "1.4.0"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// secret reads a credential from the environment, or from the file that the
// variable with _FILE appended names.
func secret(k string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	file := os.Getenv(k + "_FILE")
	if file == "" {
		return ""
	}
	b, err := os.ReadFile(file)
	if err != nil {
		log.Printf("%s_FILE: %v", k, err)
	}
	return strings.TrimSpace(string(b))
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
  musicdiary [flags] [serve]                        run the server (default)
  musicdiary [flags] token [name]                   create an API token
  musicdiary [flags] tokens                         list API tokens
  musicdiary [flags] password <pw>                  set a user's web password ("" disables in single-user mode)
  musicdiary [flags] import <file>                  import a ListenBrainz/Last.fm export file
  musicdiary [flags] backup                         write a database backup
  musicdiary [flags] user list                      list all users
  musicdiary [flags] user add <name> <pw> [--admin] create a new user
  musicdiary [flags] user delete <name>             delete a user and their listens
  musicdiary [flags] user admin <name> <on|off>     grant or revoke admin role

Flags:
`, version)
	flag.PrintDefaults()
	fmt.Fprint(os.Stderr, `
Environment: MD_LISTEN, MD_DATA, MD_BACKUPS, MD_MODULES, MD_TZ, MD_USER, MD_LASTFM_KEY, MD_FANART_KEY, MD_TMDB_TOKEN
Keys can also come from files: MD_LASTFM_KEY_FILE, MD_FANART_KEY_FILE, MD_TMDB_TOKEN_FILE
`)
}

func resolveCLIUser(st *store.Store, name string) *store.User {
	if name != "" {
		u, err := st.UserByUsername(name)
		if err != nil {
			log.Fatalf("user %q not found", name)
		}
		return u
	}
	u, err := st.DefaultUser()
	if err != nil {
		log.Fatal(err)
	}
	return u
}

func main() {
	modules := flag.String("modules", env("MD_MODULES", "music"), "enabled diary modules (music,video)")
	listen := flag.String("listen", env("MD_LISTEN", ":8420"), "listen address")
	dataDir := flag.String("data", env("MD_DATA", defaultDataDir()), "data directory (database and image cache)")
	backups := flag.String("backups", env("MD_BACKUPS", ""), "directory for database backups (default: backups in the data directory)")
	tz := flag.String("tz", env("MD_TZ", ""), "default time zone for statistics (default: system)")
	cliUser := flag.String("user", "", "username for CLI commands (default: first admin user)")
	flag.Usage = usage
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("musicdiary: ")

	if *backups == "" {
		*backups = filepath.Join(*dataDir, "backups")
	}
	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(filepath.Join(*dataDir, "musicdiary.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	// Seed server-wide API keys from the environment.
	for k, e := range map[string]string{"lastfm_key": "MD_LASTFM_KEY", "fanart_key": "MD_FANART_KEY", "tmdb_token": "MD_TMDB_TOKEN"} {
		if st.Setting(k) != "" {
			continue
		}
		if v := secret(e); v != "" {
			st.SetSetting(k, v)
		}
	}
	// Seed initial single-user username/timezone from env/flags when unset.
	if def, err := st.DefaultUser(); err == nil {
		if v := strings.TrimSpace(os.Getenv("MD_USER")); v != "" && st.UserCount() == 1 && def.Username == "me" {
			_ = st.SetUserUsername(def.ID, v)
		}
		if *tz != "" {
			if loc, err := time.LoadLocation(*tz); err == nil {
				st.SetLocation(loc)
				if def.Timezone == "" {
					_ = st.SetUserTimezone(def.ID, *tz)
				}
			} else {
				log.Printf("unknown time zone %q, using system time zone", *tz)
			}
		} else if def.Timezone != "" {
			if loc, err := time.LoadLocation(def.Timezone); err == nil {
				st.SetLocation(loc)
			}
		}
	}

	args := flag.Args()
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		serve(st, *listen, *dataDir, *backups, *modules)
	case "backup":
		f, err := backup.New(st, *backups).Create(context.Background())
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(filepath.Join(*backups, f.Name))
	case "token":
		u := resolveCLIUser(st, *cliUser)
		name := "cli"
		if len(args) > 1 {
			name = args[1]
		}
		tok, err := st.CreateToken(u.ID, name)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(tok)
	case "tokens":
		u := resolveCLIUser(st, *cliUser)
		ts, _ := st.Tokens(u.ID)
		for _, t := range ts {
			fmt.Printf("%s  %s\n", t.Token, t.Name)
		}
	case "password":
		if len(args) < 2 {
			log.Fatal("usage: musicdiary [-user <name>] password <password>")
		}
		u := resolveCLIUser(st, *cliUser)
		if args[1] == "" && st.UserCount() > 1 {
			log.Fatal("cannot remove password when multiple users exist")
		}
		hash := ""
		if args[1] != "" {
			hash = server.HashPassword(args[1])
		}
		if err := st.SetUserPassword(u.ID, hash); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("password updated for %s\n", u.Username)
	case "import":
		if len(args) < 2 {
			log.Fatal("usage: musicdiary [-user <name>] import <file>")
		}
		u := resolveCLIUser(st, *cliUser)
		importCLI(st, u.ID, args[1], *dataDir)
	case "user":
		userCLI(st, args[1:])
	default:
		usage()
		os.Exit(2)
	}
}

func userCLI(st *store.Store, args []string) {
	if len(args) == 0 {
		log.Fatal("usage: musicdiary user <list|add|delete|admin> ...")
	}
	switch args[0] {
	case "list":
		us, err := st.Users()
		if err != nil {
			log.Fatal(err)
		}
		for _, u := range us {
			role := "user"
			if u.IsAdmin {
				role = "admin"
			}
			vis := "private"
			if u.Public {
				vis = "public"
			}
			fmt.Printf("%-4d %-20s %-6s %-8s %d listens\n", u.ID, u.Username, role, vis, u.Listens)
		}
	case "add":
		var isAdmin bool
		var pos []string
		for _, a := range args[1:] {
			if a == "--admin" || a == "-admin" {
				isAdmin = true
			} else {
				pos = append(pos, a)
			}
		}
		if len(pos) < 2 {
			log.Fatal("usage: musicdiary user add <username> <password> [--admin]")
		}
		if len(pos[1]) < 6 {
			log.Fatal("password must have at least 6 characters")
		}
		u, err := st.CreateUser(pos[0], server.HashPassword(pos[1]), isAdmin)
		if err != nil {
			log.Fatal(err)
		}
		tok, err := st.CreateToken(u.ID, "default")
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("created user %s (id=%d, admin=%v)\nAPI token: %s\n", u.Username, u.ID, u.IsAdmin, tok)
	case "delete":
		if len(args) < 2 {
			log.Fatal("usage: musicdiary user delete <username>")
		}
		u, err := st.UserByUsername(args[1])
		if err != nil {
			log.Fatalf("user %q not found", args[1])
		}
		if err := st.DeleteUser(context.Background(), u.ID); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("deleted user %s\n", u.Username)
	case "admin":
		if len(args) < 3 || (args[2] != "on" && args[2] != "off") {
			log.Fatal("usage: musicdiary user admin <username> <on|off>")
		}
		u, err := st.UserByUsername(args[1])
		if err != nil {
			log.Fatalf("user %q not found", args[1])
		}
		if err := st.SetUserAdmin(u.ID, args[2] == "on"); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("admin=%s for %s\n", args[2], u.Username)
	default:
		log.Fatalf("unknown user command %q (expected list, add, delete, admin)", args[0])
	}
}

func serve(st *store.Store, listen, dataDir, backupDir, modules string) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	enr := enrich.New(st, filepath.Join(dataDir, "images"))
	imp := importer.NewManager(st, enr.Wake)
	rel := relay.New(st)
	bak := backup.New(st, backupDir)

	static, _ := fs.Sub(web.FS, "static")
	handler, err := server.New(st, enr, imp, rel, bak, static, version, filepath.Join(dataDir, "tmp"), modules)
	if err != nil {
		log.Fatal(err)
	}
	handler.StartModuleWorkers(ctx)
	go bak.Run(ctx)
	if handler.Enabled("music") {
		go enr.Run(ctx)
		go rel.Run(ctx)
		st.MarkInterruptedJobs()
		if def, err := st.DefaultUser(); err == nil && st.UserCount() == 1 {
			if ts, _ := st.Tokens(def.ID); len(ts) == 0 {
				tok, err := st.CreateToken(def.ID, "default")
				if err == nil {
					log.Printf("created API token for scrobblers (%s): %s", def.Username, tok)
				}
			}
		}
	}
	srv := &http.Server{
		Addr:              listen,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	n, _ := st.TotalListenCount(ctx)
	log.Printf("listening on %s (%d listens, %d users, data in %s)", listen, n, st.UserCount(), dataDir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func importCLI(st *store.Store, userID int64, path, dataDir string) {
	done := make(chan struct{})
	imp := importer.NewManager(st, func() { close(done) })
	// copy, since the importer removes the file afterwards
	tmp := filepath.Join(dataDir, "tmp")
	os.MkdirAll(tmp, 0o750)
	src, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	cp := filepath.Join(tmp, "cli-import-"+store.RandomHex(4))
	if err := os.WriteFile(cp, src, 0o600); err != nil {
		log.Fatal(err)
	}
	id, err := imp.StartFile(userID, cp, filepath.Base(path))
	if err != nil {
		log.Fatal(err)
	}
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-done:
			jobs, _ := st.Jobs(userID, 5)
			for _, j := range jobs {
				if j.ID == id {
					fmt.Printf("%s: %s\n", j.Status, j.Message)
				}
			}
			return
		case <-t.C:
			jobs, _ := st.Jobs(userID, 5)
			for _, j := range jobs {
				if j.ID == id {
					fmt.Printf("\r%d imported, %d skipped, %d loved  ", j.Imported, j.Skipped, j.Loved)
				}
			}
		}
	}
}
