package documents

import (
	"compress/zlib"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"

	"github.com/egoist/mygo"
	"github.com/lcgamedevelop/GAsset/src/framework/assets"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const (
	MaxSide     = 16384
	stripRows   = 256
	stripBudget = MaxSide * stripRows * 4
)

type PNGJob struct {
	id            string
	ctx           context.Context
	cancel        context.CancelCauseFunc
	scene         Scene
	width, height int
	pixels        chan []byte
	mu            sync.Mutex
	y             int
}

func NewPNGJob(ctx context.Context, scene Scene, width, height int) (*PNGJob, error) {
	if width < 1 || height < 1 || width > MaxSide || height > MaxSide || scene.SVG == "" {
		return nil, errors.New("PNG requires a rendered document and dimensions from 1 to 16384")
	}
	ctx, cancel := context.WithCancelCause(ctx)
	return &PNGJob{
		id: rand.Text(), ctx: ctx, cancel: cancel, scene: scene, width: width, height: height,
		pixels: make(chan []byte, 1),
	}, nil
}

func (j *PNGJob) Cancel() { j.cancel(context.Canceled) }

func (j *PNGJob) Fail(err error) { j.cancel(err) }

func (b *Bridge) StartPNG(page *mygo.Page, job *PNGJob) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pngJob != nil {
		return errors.New("another PNG export is in progress")
	}
	b.pngPage, b.pngJob = page, job
	return nil
}

func (b *Bridge) FinishPNG(job *PNGJob) {
	b.mu.Lock()
	if b.pngJob == job {
		b.pngPage, b.pngJob = nil, nil
	}
	b.mu.Unlock()
	job.Cancel()
}

func (b *Bridge) servePNG(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	job := b.pngJob
	if job == nil || b.pngPage == nil || mygo.CallerPage(r.Context()) != b.pngPage {
		b.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	b.mu.Unlock()
	if job.ctx.Err() != nil {
		http.Error(w, "Export ended", http.StatusGone)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/":
		serveExportAsset(w, job, "export/export.html", "text/html; charset=utf-8")
	case r.Method == http.MethodGet && r.URL.Path == "/export.js":
		serveExportAsset(w, job, "export/export.js", "text/javascript; charset=utf-8")
	case r.Method == http.MethodGet && r.URL.Path == "/job":
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": job.id, "scene": job.scene, "width": job.width, "height": job.height,
			"stripRows": stripRows,
		})
	case r.Method == http.MethodPost && r.URL.Path == "/strip":
		job.acceptStrip(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/failed" && r.URL.Query().Get("id") == job.id:
		body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		job.cancel(errors.New(string(body)))
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func serveExportAsset(w http.ResponseWriter, job *PNGJob, path, contentType string) {
	data, err := assets.Read(path)
	if err != nil {
		job.Fail(err)
		http.Error(w, "Export asset is unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(data)
}

func (j *PNGJob) acceptStrip(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	y, err := strconv.Atoi(query.Get("y"))
	j.mu.Lock()
	defer j.mu.Unlock()
	if query.Get("id") != j.id || err != nil || y != j.y || y >= j.height {
		http.Error(w, "Unexpected strip", http.StatusConflict)
		return
	}
	rows := min(stripRows, j.height-y)
	size := j.width * rows * 4
	body := http.MaxBytesReader(w, r.Body, stripBudget)
	var reader io.Reader = body
	switch query.Get("encoding") {
	case "":
	case "deflate":
		compressed, err := zlib.NewReader(body)
		if err != nil {
			http.Error(w, "Invalid compressed strip", http.StatusBadRequest)
			return
		}
		defer compressed.Close()
		reader = compressed
	default:
		http.Error(w, "Unsupported strip encoding", http.StatusBadRequest)
		return
	}
	data, err := io.ReadAll(io.LimitReader(reader, int64(size)+1))
	if err != nil || len(data) != size {
		http.Error(w, "Invalid strip payload", http.StatusBadRequest)
		return
	}
	select {
	case <-j.ctx.Done():
		http.Error(w, "Export ended", http.StatusGone)
	case j.pixels <- data:
		j.y += rows
		w.WriteHeader(http.StatusNoContent)
	}
}

func (j *PNGJob) Save(path string, replace bool, scope *library.Session, progress func(int)) error {
	source := &stripImage{job: j, top: -stripRows, progress: progress}
	encode := func(file *os.File) error {
		encoder := png.Encoder{CompressionLevel: png.BestSpeed}
		err := encoder.Encode(contextWriter{ctx: j.ctx, out: file}, source)
		return errors.Join(err, context.Cause(j.ctx))
	}
	if scope != nil {
		return scope.WriteMountedFileContext(j.ctx, path, replace, encode)
	}
	if replace {
		return library.ReplaceFileContext(j.ctx, path, encode)
	}
	return library.CreateFileContext(j.ctx, path, encode)
}

type contextWriter struct {
	ctx context.Context
	out io.Writer
}

func (w contextWriter) Write(bytes []byte) (int, error) {
	if err := context.Cause(w.ctx); err != nil {
		return 0, err
	}
	return w.out.Write(bytes)
}

type stripImage struct {
	job      *PNGJob
	top      int
	strip    *image.NRGBA
	progress func(int)
}

func (s *stripImage) Bounds() image.Rectangle {
	return image.Rect(0, 0, s.job.width, s.job.height)
}

func (*stripImage) ColorModel() color.Model { return color.NRGBAModel }
func (*stripImage) Opaque() bool            { return false }

func (s *stripImage) At(x, y int) color.Color {
	if y >= s.top+stripRows {
		s.load(y)
	}
	if s.strip == nil {
		return color.NRGBA{}
	}
	return s.strip.NRGBAAt(x, y)
}

func (s *stripImage) load(top int) {
	j := s.job
	s.top = top
	rows := min(stripRows, j.height-top)
	select {
	case <-j.ctx.Done():
		return
	case pixels := <-j.pixels:
		s.strip = &image.NRGBA{Pix: pixels, Stride: j.width * 4, Rect: image.Rect(0, top, j.width, top+rows)}
	}
	if s.progress != nil {
		s.progress(top + rows)
	}
}
