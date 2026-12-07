package tui

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const maxImageBytes = 10 * 1024 * 1024

// AttachedImage stores an image pasted from clipboard or dropped as a file path.
// Raw bytes are kept until prompt submission and encoded lazily to Base64 at send time.
type AttachedImage struct {
	Label      string
	MimeType   string
	RawData    []byte
	Base64Data string
	SizeBytes  int
}

var preferredImageMimes = []string{
	"image/png",
	"image/jpeg",
	"image/webp",
	"image/gif",
}

// ReadClipboardImage reads an image (or image file URI/path) from the Wayland or X11 clipboard.
// Returns (nil, nil) if the clipboard currently contains no image.
func ReadClipboardImage(ctx context.Context) (*AttachedImage, error) {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if _, err := exec.LookPath("wl-paste"); err == nil {
			img, err := readWaylandClipboardImage(ctx)
			if err == nil && img != nil {
				return img, nil
			}
			if err != nil {
				return nil, err
			}
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if _, err := exec.LookPath("xclip"); err == nil {
			return readX11ClipboardImage(ctx)
		}
	}
	return nil, nil
}

func readWaylandClipboardImage(ctx context.Context) (*AttachedImage, error) {
	typesOut, err := exec.CommandContext(ctx, "wl-paste", "--list-types").Output()
	if err != nil {
		return nil, nil
	}
	types := strings.Fields(string(typesOut))
	for _, want := range preferredImageMimes {
		if containsFold(types, want) {
			raw, err := exec.CommandContext(ctx, "wl-paste", "--type", want).Output()
			if err != nil {
				return nil, fmt.Errorf("wl-paste %s: %w", want, err)
			}
			return encodeImageBytes("clipboard"+extForMime(want), want, raw)
		}
	}
	// Check URI list or plain text pointing to a local image file.
	for _, t := range []string{"text/uri-list", "text/plain", "UTF8_STRING"} {
		if containsFold(types, t) {
			raw, err := exec.CommandContext(ctx, "wl-paste", "--no-newline", "--type", t).Output()
			if err == nil {
				if img := tryLoadImageFromClipboardText(string(raw)); img != nil {
					return img, nil
				}
			}
		}
	}
	return nil, nil
}

func readX11ClipboardImage(ctx context.Context) (*AttachedImage, error) {
	targetsOut, err := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-t", "TARGETS", "-o").Output()
	if err != nil {
		return nil, nil
	}
	targets := strings.Fields(string(targetsOut))
	for _, want := range preferredImageMimes {
		if containsFold(targets, want) {
			raw, err := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-t", want, "-o").Output()
			if err != nil {
				return nil, fmt.Errorf("xclip %s: %w", want, err)
			}
			return encodeImageBytes("clipboard"+extForMime(want), want, raw)
		}
	}
	if containsFold(targets, "text/uri-list") || containsFold(targets, "UTF8_STRING") || containsFold(targets, "STRING") {
		raw, err := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-o").Output()
		if err == nil {
			if img := tryLoadImageFromClipboardText(string(raw)); img != nil {
				return img, nil
			}
		}
	}
	return nil, nil
}

// ReadClipboardText reads plain text from the Wayland or X11 clipboard.
func ReadClipboardText(ctx context.Context) (string, error) {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if _, err := exec.LookPath("wl-paste"); err == nil {
			out, err := exec.CommandContext(ctx, "wl-paste", "--no-newline").Output()
			if err == nil {
				return string(out), nil
			}
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if _, err := exec.LookPath("xclip"); err == nil {
			out, err := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-o").Output()
			if err == nil {
				return string(out), nil
			}
		}
	}
	return "", fmt.Errorf("clipboard kosong atau tool wl-paste/xclip tidak tersedia")
}

// WriteClipboardText writes text to the Wayland or X11 clipboard.
func WriteClipboardText(ctx context.Context, text string) error {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if _, err := exec.LookPath("wl-copy"); err == nil {
			cmd := exec.CommandContext(ctx, "wl-copy")
			cmd.Stdin = strings.NewReader(text)
			if err := cmd.Run(); err == nil {
				return nil
			}
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if _, err := exec.LookPath("xclip"); err == nil {
			cmd := exec.CommandContext(ctx, "xclip", "-selection", "clipboard")
			cmd.Stdin = strings.NewReader(text)
			if err := cmd.Run(); err == nil {
				return nil
			}
		}
	}
	return fmt.Errorf("gagal menulis ke clipboard (butuh wl-copy atau xclip)")
}

// LoadImageFile reads a local image file and encodes it as AttachedImage.
func LoadImageFile(rawPath string) (*AttachedImage, error) {
	clean := cleanPastedPath(rawPath)
	if clean == "" {
		return nil, fmt.Errorf("empty image path")
	}
	mime := imageMimeByExt(clean)
	if mime == "" {
		return nil, fmt.Errorf("unsupported image extension: %s", filepath.Ext(clean))
	}
	info, err := os.Stat(clean)
	if err != nil || info.IsDir() {
		return nil, fmt.Errorf("image file not found: %s", clean)
	}
	if info.Size() > maxImageBytes {
		return nil, fmt.Errorf("image %s exceeds 10MB limit", filepath.Base(clean))
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return nil, err
	}
	return encodeImageBytes(filepath.Base(clean), mime, raw)
}

func tryLoadImageFromClipboardText(raw string) *AttachedImage {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if img, err := LoadImageFile(line); err == nil {
			return img
		}
	}
	return nil
}

func cleanPastedPath(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `"'`)
	if strings.HasPrefix(s, "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			s = u.Path
		}
	}
	return s
}

func encodeImageBytes(label, mime string, raw []byte) (*AttachedImage, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("empty image data")
	}
	if len(raw) > maxImageBytes {
		return nil, fmt.Errorf("image exceeds 10MB limit (%d bytes)", len(raw))
	}
	return &AttachedImage{
		Label:     label,
		MimeType:  mime,
		RawData:   raw,
		SizeBytes: len(raw),
	}, nil
}

func imageMimeByExt(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return ""
	}
}

func extForMime(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".img"
	}
}

func containsFold(items []string, target string) bool {
	for _, it := range items {
		if strings.EqualFold(strings.TrimSpace(it), target) {
			return true
		}
	}
	return false
}

// TryLoadPastedImagePath checks whether a pasted single-line string points to
// an existing local image file.
func TryLoadPastedImagePath(pasted string) (*AttachedImage, bool) {
	if strings.Contains(strings.TrimSpace(pasted), "\n") {
		return nil, false
	}
	clean := cleanPastedPath(pasted)
	if imageMimeByExt(clean) == "" {
		return nil, false
	}
	if _, err := os.Stat(clean); err != nil {
		return nil, false
	}
	img, err := LoadImageFile(clean)
	if err != nil {
		return nil, false
	}
	return img, true
}

// FormatByteSize renders a human-readable KB/MB size.
func FormatByteSize(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%d KB", n/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

var _ = bytes.TrimSpace
