package build

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/feed"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/internal/routes"
)

const loopback = "127.0.0.1"

// Serve prepares a preview and serves it on the given port. Hugo's development
// server renders the pages. A small server in front of it answers the requests
// for local media straight from the media root: nothing is copied or linked into
// Hugo's output, so Hugo can never write over the authored files.
//
// The server reads its data for as long as it runs, so it has its own directory,
// which no other command changes.
func Serve(o *Options, port int) error {
	if port < 1 || port > 65535 { // the address is needed before the server runs
		return fmt.Errorf("port %d is not between 1 and 65535", port)
	}
	o.Preview, o.serving = true, true
	if o.Environment == "" && os.Getenv("HUGO_ENVIRONMENT") == "" && os.Getenv("HUGO_ENV") == "" {
		// The default of Hugo's server. Prepare must read the same configuration.
		o.Environment = "development"
	}
	name := fmt.Sprintf("serve-%d", port)
	dir := filepath.Join(o.Site, filepath.FromSlash(outputDir), name)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	lock, err := tryLock(dir + lockSuffix)
	if err != nil {
		return err
	}
	if lock == nil {
		return fmt.Errorf("another server for this site already uses port %d", port)
	}
	defer lock.Close()
	// Before the preparation, which takes a while.
	bind := cmp.Or(o.Bind, loopback)
	listener, err := net.Listen("tcp", net.JoinHostPort(bind, strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("cannot listen on port %d: %w", port, err)
	}
	defer listener.Close()
	if o.BaseURL == "" {
		if o.BaseURL, err = o.localBaseURL(bind, port); err != nil {
			return err
		}
	}

	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	o.dataDir = path.Join(outputDir, name)
	if err := o.prepare(dir); err != nil {
		return errors.Join(err, os.RemoveAll(dir))
	}
	if err := os.RemoveAll(filepath.Join(dir, staticDir)); err != nil {
		return err
	}
	media, err := o.mediaHandler(dir)
	if err != nil {
		return err
	}
	if media.root != nil {
		defer media.root.Close()
	}
	return o.runServer(listener, media)
}

// localBaseURL is the configured base URL, moved to the address of this server.
func (o *Options) localBaseURL(bind string, port int) (string, error) {
	configured, err := o.siteConfig()
	if err != nil {
		return "", err
	}
	u, err := url.Parse(configured.BaseURL)
	if err != nil {
		return "", errors.New("site configuration: baseURL: is not a valid URL")
	}
	host := net.JoinHostPort(publicHost(bind), strconv.Itoa(port))
	return "http://" + host + "/" + strings.TrimPrefix(u.EscapedPath(), "/"), nil
}

// publicHost is the host name that reaches a server listening on bind. The name
// localhost stands for 127.0.0.1 and ::1 only, not for other loopback addresses.
func publicHost(bind string) string {
	ip := net.ParseIP(bind)
	if bind == "" || ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback) || ip.IsUnspecified() {
		return "localhost"
	}
	return bind
}

// mediaHandler serves the feeds and the selected local assets and passes
// everything else on.
type mediaHandler struct {
	base   string                     // base URL of the site
	assets map[string]inventory.Asset // local assets by destination
	root   *os.Root                   // nil without local assets
	feeds  map[string][]byte          // by output path
	log    *log.Logger
	next   http.Handler
}

// mediaHandler reads what prepare has written to dir.
func (o *Options) mediaHandler(dir string) (*mediaHandler, error) {
	catalog, inv, err := readPrepared(o, dir)
	if err != nil {
		return nil, err
	}
	h := &mediaHandler{base: catalog.BaseURL, assets: map[string]inventory.Asset{}, feeds: map[string][]byte{}, log: log.New(o.Log, "", 0)}
	for _, show := range catalog.Shows {
		if h.feeds[show.Feed.Path], err = o.readFeed(dir, show); err != nil {
			return nil, err
		}
	}
	for _, a := range inv.Assets {
		if a.Mode == inventory.Local {
			h.assets[a.Destination] = a
		}
	}
	if len(h.assets) == 0 {
		return h, nil
	}
	h.root, err = o.openMediaRoot(catalog.MediaRoot)
	return h, err
}

func (h *mediaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if rel, ok := routes.RelativePath(h.base, r.URL.Path); ok {
			if a, ok := h.assets[rel]; ok {
				h.serveAsset(w, r, a)
				return
			}
			if body, ok := h.feeds[rel]; ok {
				w.Header().Set("Content-Type", feed.MIMEType+"; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
				return
			}
		}
	}
	h.next.ServeHTTP(w, r)
}

func (h *mediaHandler) serveAsset(w http.ResponseWriter, r *http.Request, a inventory.Asset) {
	f, _, err := media.Open(h.root, a.Source)
	if err != nil {
		h.log.Printf("warning: media file %q is not available", a.Source)
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	contentType := a.MIMEType
	if strings.HasPrefix(contentType, "text/") {
		contentType += "; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	// The author may replace the file at any time. Its size and modification time
	// do not prove that it is the same, and hashing it for every request would
	// make seeking slow. So there is neither ETag nor Last-Modified: nothing that a
	// client has kept can be confirmed, and If-Range gives the complete file.
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, f)
}

// proxy passes requests on to Hugo's server, including the WebSocket of live
// reload.
func proxy(address string, logger *log.Logger) *httputil.ReverseProxy {
	target := &url.URL{Scheme: "http", Host: address}
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			// Hugo compares the host with the origin of a WebSocket.
			r.Out.Host = r.In.Host
			if host, ok := r.In.Header["X-Forwarded-Host"]; ok {
				r.Out.Header["X-Forwarded-Host"] = host
			}
		},
		Transport: &http.Transport{}, // never through a proxy of the environment
		ErrorLog:  logger,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			// Hugo does not listen before its first build is done.
			if op, ok := errors.AsType[*net.OpError](err); !ok || op.Op != "dial" {
				logger.Printf("warning: development server: %v", err)
			}
			http.Error(w, "the development server does not answer yet", http.StatusBadGateway)
		},
	}
}

// freePort returns a port of the loopback address that is free right now.
func freePort() (int, error) {
	l, err := net.Listen("tcp", net.JoinHostPort(loopback, "0"))
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// browserPort is the port a browser uses for the base URL.
func browserPort(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", errors.New("base URL: is not a valid URL")
	}
	if u.Scheme == "https" {
		return cmp.Or(u.Port(), "443"), nil
	}
	return cmp.Or(u.Port(), "80"), nil
}

// runServer runs Hugo's server behind the listener until one of them ends or the
// process is asked to stop. Hugo renders to memory, so that pages with preview
// addresses never end up in a directory that somebody might deploy.
func (o *Options) runServer(listener net.Listener, media *mediaHandler) error {
	port, err := freePort()
	if err != nil {
		return err
	}
	liveReload, err := browserPort(o.BaseURL)
	if err != nil {
		return err
	}
	cmd, err := o.command(nil, "server",
		"--bind", loopback, "--port", strconv.Itoa(port), "--appendPort=false",
		"--liveReloadPort", liveReload, "--renderToMemory",
		"--buildDrafts", "--buildFuture", "--buildExpired",
	)
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	media.next = proxy(net.JoinHostPort(loopback, strconv.Itoa(port)), media.log)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	if err := cmd.Start(); err != nil {
		if pe, ok := errors.AsType[*fs.PathError](err); ok {
			err = pe.Err // the path is absolute
		}
		return fmt.Errorf("cannot start Hugo: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	server := &http.Server{Handler: media, ErrorLog: media.log, ReadHeaderTimeout: 10 * time.Second}
	defer server.Close()
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()

	select {
	case <-stop:
		stopProcess(cmd.Process, exited)
		return nil
	case err := <-failed:
		stopProcess(cmd.Process, exited)
		return err
	case err := <-exited:
		if err == nil {
			return nil
		}
		// Ctrl-C reaches Hugo too, which may end before the signal is seen here.
		select {
		case <-stop:
			return nil
		case <-time.After(100 * time.Millisecond):
			return fmt.Errorf("hugo's server stopped: %w", err)
		}
	}
}

// stopProcess ends a child and waits for it. Windows cannot ask politely.
func stopProcess(p *os.Process, exited <-chan error) {
	if err := p.Signal(syscall.SIGTERM); err != nil {
		_ = p.Kill() // fails only if it has ended already
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		_ = p.Kill()
		<-exited
	}
}
