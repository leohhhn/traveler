// Command server runs the travel tracker.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/leohhhn/traveler/internal/geo"
	"github.com/leohhhn/traveler/internal/store"
	"github.com/leohhhn/traveler/internal/web"
	assets "github.com/leohhhn/traveler/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "traveler:", err)
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// urlScheme matches the start of a URL. A single letter is a Windows drive.
var urlScheme = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]+):`)

// databasePath turns DATABASE_URL, a plain path or a file: URL, into the path of
// a SQLite file. Anything else is refused, so that it is not taken for a file
// name. Errors never repeat the value, which may hold a password or token.
func databasePath(url string) (string, error) {
	fail := func(format string, args ...any) (string, error) {
		return "", fmt.Errorf("DATABASE_URL: "+format+"; use file:PATH or the path of a SQLite file", args...)
	}
	path := strings.TrimSpace(url)
	if m := urlScheme.FindStringSubmatch(path); m != nil {
		if !strings.EqualFold(m[1], "file") {
			return fail("%s: is not supported", m[1])
		}
		path = path[len(m[0]):]
		// file://HOST/PATH can only mean a file on this computer.
		if rest, ok := strings.CutPrefix(path, "//"); ok {
			host, abs, _ := strings.Cut(rest, "/")
			if host != "" && !strings.EqualFold(host, "localhost") {
				return fail("file:// takes an absolute path, as in file:///var/lib/traveler.db")
			}
			path = "/" + abs
		}
	}
	switch {
	case strings.Trim(path, "/") == "":
		return fail("no file is named")
	case strings.HasPrefix(path, ":") || urlScheme.MatchString(path):
		return fail("this is not a file name")
	case strings.ContainsAny(path, "?#"):
		return fail("parameters after ? or # are not supported")
	}
	return path, nil
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	host, port := env("HOST", "127.0.0.1"), env("PORT", "8080")
	// There is no login yet, so only this computer may connect.
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("HOST=%s: only local addresses are allowed until login is built", host)
	}
	if _, err := assets.Static.Open("static/dist/app.js"); err != nil {
		return errors.New("the frontend is not built; run `make run`")
	}
	data, err := geo.Load()
	if err != nil {
		return err
	}
	path, err := databasePath(env("DATABASE_URL", "file:data/traveler.db"))
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, path)
	if err != nil {
		return err
	}
	defer db.Close()

	listener, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	_, port, err = net.SplitHostPort(listener.Addr().String()) // resolves port 0
	if err != nil {
		return err
	}
	hosts := []string{net.JoinHostPort(host, port)}
	for _, h := range []string{"localhost", "127.0.0.1", "::1"} {
		hosts = append(hosts, net.JoinHostPort(h, port))
	}
	handler, err := web.New(web.Config{Store: db, Geo: data, Static: assets.Static, Hosts: hosts})
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	slog.Info("listening", "url", "http://"+net.JoinHostPort(host, port))

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
