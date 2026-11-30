package rendering

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

//go:embed assets
var assets embed.FS

type Source struct {
	Kind            string `json:"kind"`
	Body            string `json:"body"`
	CoverBackground string `json:"coverBackground,omitempty"`
}

type Diagnostic struct {
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

func (d Diagnostic) Error() string {
	return fmt.Sprintf("%d:%d %s", d.Line, d.Column, d.Message)
}

type Renderer struct {
	ctx        context.Context
	mu         sync.Mutex
	generation *browserGeneration
	closed     bool
	slots      chan struct{}
}

type browserGeneration struct {
	context context.Context
	address string
	ready   chan struct{}
	err     error
	stop    func()
}

func (g *browserGeneration) dead() bool {
	select {
	case <-g.ready:
	default:
		return false
	}
	if g.err != nil || g.context.Err() != nil {
		return true
	}
	browser := chromedp.FromContext(g.context).Browser
	if browser == nil {
		return true
	}
	select {
	case <-browser.LostConnection:
		return true
	default:
		return false
	}
}

func New(ctx context.Context) *Renderer {
	return &Renderer{ctx: ctx, slots: make(chan struct{}, 2)}
}

func (r *Renderer) start() (*browserGeneration, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.ctx.Err() != nil {
		return nil, errors.New("document renderer is closing")
	}
	if r.generation != nil && !r.generation.dead() {
		return r.generation, nil
	}
	if r.generation != nil {
		r.generation.stop()
		r.generation = nil
	}
	bundle, err := assets.ReadFile("assets/thumbnail.js")
	if err != nil {
		return nil, errors.New("build the offline renderer before requesting document thumbnails")
	}
	executable, err := browserPath()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; img-src data: blob:; font-src 'self' data:; connect-src 'none'")
		switch request.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><meta charset="utf-8"><script type="module" src="/thumbnail.js"></script></html>`))
		case "/thumbnail.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(bundle)
		default:
			const fontPrefix = "/diagram-cjk/"
			name, ok := strings.CutPrefix(request.URL.Path, fontPrefix)
			if !ok || path.Base(name) != name || path.Ext(name) != ".js" {
				http.NotFound(w, request)
				return
			}
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			http.ServeFileFS(w, request, assets, "assets"+fontPrefix+name)
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ModifyCmdFunc(hideProcess))
	if executable != "" {
		options = append(options, chromedp.ExecPath(executable))
	}
	allocation, stopAllocation := chromedp.NewExecAllocator(r.ctx, options...)
	browser, stopBrowser := chromedp.NewContext(allocation)
	generation := &browserGeneration{
		context: browser, address: "http://" + listener.Addr().String() + "/", ready: make(chan struct{}),
	}
	var once sync.Once
	generation.stop = func() {
		once.Do(func() {
			stopBrowser()
			stopAllocation()
			_ = server.Close()
		})
	}
	r.generation = generation
	go func() { _ = server.Serve(listener) }()
	go func() {
		timer := time.AfterFunc(20*time.Second, generation.stop)
		if err := chromedp.Run(browser); err != nil {
			generation.err = fmt.Errorf("start the document rendering browser: %w", err)
		}
		timer.Stop()
		close(generation.ready)
	}()
	return generation, nil
}

func (r *Renderer) Render(ctx context.Context, source Source, bounds int) ([]byte, error) {
	payload, err := json.Marshal(source)
	if err != nil {
		return nil, err
	}
	var result struct {
		PNG string `json:"png"`
	}
	err = r.evaluate(ctx, "renderThumbnail", string(payload)+", "+strconv.Itoa(bounds), &result)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(result.PNG)
}

// ValidateMermaid parses a standalone source with the same Mermaid parser used by the viewer.
func (r *Renderer) ValidateMermaid(ctx context.Context, kind, body string) ([]Diagnostic, error) {
	arguments, err := json.Marshal([2]string{kind, body})
	if err != nil {
		return nil, err
	}
	var diagnostics []Diagnostic
	err = r.evaluate(ctx, "validateMermaid", "..."+string(arguments), &diagnostics)
	return diagnostics, err
}

func (r *Renderer) evaluate(ctx context.Context, function, arguments string, result any) error {
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	generation, err := r.start()
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-generation.ready:
		if generation.err != nil {
			return generation.err
		}
	}
	page, cancelPage := chromedp.NewContext(generation.context)
	defer cancelPage()
	life, cancel := context.WithTimeout(page, 30*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	return chromedp.Run(life,
		chromedp.Navigate(generation.address),
		chromedp.Poll("Boolean(window."+function+")", nil),
		chromedp.Evaluate("window."+function+"("+arguments+")", result,
			func(params *cdpruntime.EvaluateParams) *cdpruntime.EvaluateParams {
				return params.WithAwaitPromise(true)
			}),
	)
}

func (r *Renderer) Close() {
	r.mu.Lock()
	r.closed = true
	generation := r.generation
	r.mu.Unlock()
	if generation != nil {
		generation.stop()
	}
}

func browserPath() (string, error) {
	const override = "GASSET_RENDER_BROWSER"
	if configured := os.Getenv(override); configured != "" {
		if !filepath.IsAbs(configured) {
			return "", fmt.Errorf("%s must be an absolute path to a Chrome-compatible executable", override)
		}
		executable, err := exec.LookPath(configured)
		if err != nil {
			return "", fmt.Errorf("cannot use the document rendering browser configured by %s: %w", override, err)
		}
		return executable, nil
	}
	if runtime.GOOS == "windows" {
		for _, prefix := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
			for _, name := range []string{"Microsoft/Edge/Application/msedge.exe", "Google/Chrome/Application/chrome.exe"} {
				candidate := filepath.Join(prefix, filepath.FromSlash(name))
				if _, err := os.Stat(candidate); err == nil {
					return candidate, nil
				}
			}
		}
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "chrome-headless-shell"} {
		if candidate, err := exec.LookPath(name); err == nil {
			return candidate, nil
		}
	}
	return "", nil // Let the native allocator try standard installation paths.
}
