package previewmedia

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	dds "github.com/kaiser-chris/dds-go"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const mediaTimeLimit = 18 * time.Second

func Render(ctx context.Context, request sdk.ThumbnailRequest, common bool) (sdk.ThumbnailResult, error) {
	if !filepath.IsAbs(request.Input) || !filepath.IsAbs(request.Output) ||
		filepath.Dir(request.Input) != filepath.Dir(request.Output) || request.Input == request.Output ||
		(request.Bounds != 128 && request.Bounds != 256) || request.MaxPixels < 1 || request.MaxPixels > media.PixelLimit {
		return sdk.ThumbnailResult{}, errors.New("invalid staged thumbnail request")
	}
	ctx, cancel := context.WithTimeout(ctx, mediaTimeLimit)
	defer cancel()
	info, err := os.Lstat(request.Input)
	if err != nil || !info.Mode().IsRegular() || info.Size() > sdk.ThumbnailInputLimit {
		return sdk.ThumbnailResult{}, errors.New("invalid thumbnail input slot")
	}
	var pixels []byte
	switch {
	case common:
		data, err := os.ReadFile(request.Input)
		if err != nil {
			return sdk.ThumbnailResult{}, err
		}
		pixels, err = media.ThumbnailWithin(data, request.Bounds, request.MaxPixels)
		if err != nil {
			return sdk.ThumbnailResult{}, err
		}
	case request.Format == "dds":
		pixels, err = texture(request)
	case request.Format == "psd":
		pixels, err = photoshop(ctx, request)
	case request.Format == "exr" || request.Format == "hdr":
		pixels, err = hdrPreview(ctx, request)
	default:
		pixels, err = decodeMedia(ctx, request)
	}
	if err != nil {
		return sdk.ThumbnailResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return sdk.ThumbnailResult{}, err
	}
	if len(pixels) == 0 || len(pixels) > sdk.ThumbnailOutputLimit {
		return sdk.ThumbnailResult{}, errors.New("decoder exceeded its PNG output budget")
	}
	slot, err := os.OpenFile(request.Output, os.O_WRONLY, 0)
	if err != nil {
		return sdk.ThumbnailResult{}, err
	}
	info, err = slot.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		_ = slot.Close()
		return sdk.ThumbnailResult{}, errors.New("invalid thumbnail output slot")
	}
	written, err := slot.Write(pixels)
	return sdk.ThumbnailResult{Bytes: int64(written)}, errors.Join(err, slot.Close())
}

func texture(request sdk.ThumbnailRequest) ([]byte, error) {
	data, err := os.ReadFile(request.Input)
	if err != nil {
		return nil, err
	}
	config, err := dds.ReadHeader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("invalid DDS texture: %w", err)
	}
	if config.Faces != 0 || config.Depth != 1 || config.ArraySize != 1 || !config.CanDecode() {
		return nil, errors.New("unsupported DDS preview; expected a decodable 2D texture")
	}
	if !withinPixels(int64(config.Width), int64(config.Height), request.MaxPixels) {
		return nil, errors.New("DDS texture exceeds the configured decode pixel limit")
	}
	file, err := dds.Parse(data)
	if err != nil {
		return nil, err
	}
	// The largest mip preserves the source's orientation and reference color.
	pixels, err := file.Decode(0, 0)
	if err != nil {
		return nil, err
	}
	return media.EncodeThumbnail(pixels, request.Bounds)
}

func withinPixels(width, height, maxPixels int64) bool {
	return width > 0 && height > 0 && width <= maxPixels/height
}

type inputFormat struct {
	demuxer, decoder string
	audio, video     bool
}

var formats = map[string]inputFormat{
	"psd":  {demuxer: "image2pipe", decoder: "psd"},
	"tga":  {demuxer: "image2", decoder: "targa"},
	"exr":  {demuxer: "image2pipe", decoder: "exr"},
	"hdr":  {demuxer: "image2pipe", decoder: "hdr"},
	"wav":  {demuxer: "wav", audio: true},
	"aiff": {demuxer: "aiff", audio: true}, "aif": {demuxer: "aiff", audio: true},
	"mp3": {demuxer: "mp3", audio: true}, "flac": {demuxer: "flac", audio: true},
	"ogg": {demuxer: "ogg", audio: true}, "opus": {demuxer: "ogg", audio: true},
	"m4a": {demuxer: "mov", audio: true}, "aac": {demuxer: "aac", audio: true},
	"mp4": {demuxer: "mov", video: true}, "mov": {demuxer: "mov", video: true},
	"webm": {demuxer: "matroska", video: true}, "mkv": {demuxer: "matroska", video: true},
	"avi": {demuxer: "avi", video: true},
}

func decodeMedia(ctx context.Context, request sdk.ThumbnailRequest) ([]byte, error) {
	format, ok := formats[request.Format]
	if !ok {
		return nil, errors.New("unsupported preview format")
	}
	executable, err := decoder()
	if err != nil {
		return nil, err
	}
	bound := strconv.Itoa(request.Bounds)
	args := decoderInput(request, format)
	if format.audio {
		wave := "[0:a:0]atrim=duration=12,aformat=channel_layouts=mono,showwavespic=s=" +
			bound + "x" + strconv.Itoa(request.Bounds/2) + ":colors=0x3DBAAD:scale=sqrt[v]"
		args = append(args, "-filter_complex", wave, "-map", "[v]")
	} else {
		filter := "scale=w='min(iw," + bound + ")':h='min(ih," + bound + ")':force_original_aspect_ratio=decrease:flags=area,setsar=1"
		if format.video {
			filter += ",thumbnail=12"
		}
		args = append(args, "-map", "0:v:0", "-vf", filter)
	}
	args = append(args, "-an", "-sn", "-dn", "-frames:v", "1", "-c:v", "png", "-pix_fmt", "rgba",
		"-threads", "1", "-f", "image2pipe", "pipe:1")
	command := exec.CommandContext(ctx, executable, args...)
	configureProcess(command)
	command.Dir = filepath.Dir(request.Input)
	command.WaitDelay = 2 * time.Second
	output := &limitedBuffer{limit: sdk.ThumbnailOutputLimit}
	command.Stdout = output
	command.Stderr = io.Discard
	if err := command.Run(); err != nil || output.Len() == 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("cannot decode %s preview; source is corrupt, unsupported, or exceeds the decode budget", request.Format)
	}
	return output.Bytes(), nil
}

func decoderInput(request sdk.ThumbnailRequest, format inputFormat) []string {
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-xerror", "-max_alloc", "134217728",
		"-filter_threads", "1", "-filter_complex_threads", "1", "-threads", "1",
		"-probesize", "8388608", "-analyzeduration", "4000000", "-max_pixels", strconv.FormatInt(request.MaxPixels, 10),
		"-protocol_whitelist", "file,pipe", "-f", format.demuxer}
	if format.decoder != "" {
		args = append(args, "-c:v", format.decoder)
	}
	if format.demuxer == "mov" {
		args = append(args, "-enable_drefs", "0", "-use_absolute_path", "0")
	}
	if format.demuxer == "image2" {
		args = append(args, "-pattern_type", "none")
	}
	return append(args, "-i", request.Input)
}

type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("decoder exceeded the PNG byte limit")
	}
	return b.Buffer.Write(p)
}

var decoder = sync.OnceValues(prepareDecoder)

func prepareDecoder() (string, error) {
	filename := "ffmpeg"
	if runtime.GOOS == "windows" {
		filename += ".exe"
	}
	directory := "payload/" + runtime.GOOS + "-" + runtime.GOARCH + "/"
	data, err := payload.ReadFile(directory + filename)
	if err != nil {
		return "", errors.New("the packaged media decoder is unavailable")
	}
	digest := sha256.Sum256(data)
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	targetDir := filepath.Join(cache, "GAsset", "media-decoder", hex.EncodeToString(digest[:]))
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(targetDir, filename)
	valid := func() bool {
		info, err := os.Lstat(target)
		if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(data)) {
			return false
		}
		existing, err := os.Open(target)
		if err != nil {
			return false
		}
		defer existing.Close()
		hash := sha256.New()
		_, err = io.Copy(hash, existing)
		return err == nil && bytes.Equal(hash.Sum(nil), digest[:])
	}
	if !valid() {
		err := library.ReplaceFile(target, func(file *os.File) error {
			if _, err := file.Write(data); err != nil {
				return err
			}
			return file.Chmod(0o700)
		})
		if err != nil && !valid() {
			return "", err
		}
	}
	notice, err := payload.ReadFile(directory + "build.txt")
	if err != nil {
		return "", err
	}
	noticePath := filepath.Join(targetDir, "FFmpeg-NOTICE.txt")
	if existing, _ := os.ReadFile(noticePath); !bytes.Equal(existing, notice) {
		if err := library.ReplaceFile(noticePath, func(file *os.File) error {
			_, err := file.Write(notice)
			return err
		}); err != nil {
			return "", err
		}
	}
	return target, nil
}
