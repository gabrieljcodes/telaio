package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/telaio/telaio/internal/procguard"
)

// ProbeResult holds dimensions and timeline metadata extracted from a media asset.
type ProbeResult struct {
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Frames    int     `json:"frames"`
	FPS       float64 `json:"fps"`
	DurationS float64 `json:"duration_s"`
	HasAudio  bool    `json:"has_audio"`
}

// ProbeFile inspects media metadata using ffprobe when available, falling back to pure-Go
// decoders (PNG/JPEG/WebP) for images when ffprobe is disabled or absent.
func ProbeFile(ctx context.Context, path, mediaType string, disableFFprobe bool) ProbeResult {
	var res ProbeResult
	if !disableFFprobe {
		if probed, ok := probeWithFFprobe(ctx, path); ok {
			res = probed
		}
	}
	if mediaType == "image" && (res.Width == 0 || res.Height == 0) {
		if w, h, ok := probeImagePureGo(path); ok {
			res.Width = w
			res.Height = h
			res.Frames = 1
		}
	}
	if mediaType == "image" && res.Frames == 0 && res.Width > 0 {
		res.Frames = 1
	}
	return res
}

type ffprobeOutput struct {
	Streams []struct {
		CodecType    string `json:"codec_type"`
		Width        int    `json:"width"`
		Height       int    `json:"height"`
		NbFrames     string `json:"nb_frames"`
		AvgFrameRate string `json:"avg_frame_rate"`
		RFrameRate   string `json:"r_frame_rate"`
		Duration     string `json:"duration"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

func probeWithFFprobe(ctx context.Context, path string) (ProbeResult, bool) {
	bin, err := exec.LookPath("ffprobe")
	if err != nil {
		return ProbeResult{}, false
	}
	pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	cmd := exec.CommandContext(pctx, bin,
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		path,
	)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	mc := procguard.Wrap(cmd)
	if err := mc.Start(); err != nil {
		return ProbeResult{}, false
	}
	if err := mc.Wait(); err != nil {
		return ProbeResult{}, false
	}

	var parsed ffprobeOutput
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		return ProbeResult{}, false
	}

	var res ProbeResult
	if d, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && d > 0 {
		res.DurationS = d
	}

	for _, s := range parsed.Streams {
		switch s.CodecType {
		case "video":
			if res.Width == 0 && s.Width > 0 {
				res.Width = s.Width
				res.Height = s.Height
			}
			if res.Frames == 0 {
				if n, err := strconv.Atoi(strings.TrimSpace(s.NbFrames)); err == nil && n > 0 {
					res.Frames = n
				}
			}
			if res.FPS == 0 {
				if fps := parseFFprobeRate(s.AvgFrameRate); fps > 0 {
					res.FPS = fps
				} else if fps := parseFFprobeRate(s.RFrameRate); fps > 0 {
					res.FPS = fps
				}
			}
			if res.DurationS == 0 {
				if d, err := strconv.ParseFloat(strings.TrimSpace(s.Duration), 64); err == nil && d > 0 {
					res.DurationS = d
				}
			}
		case "audio":
			res.HasAudio = true
			if res.DurationS == 0 {
				if d, err := strconv.ParseFloat(strings.TrimSpace(s.Duration), 64); err == nil && d > 0 {
					res.DurationS = d
				}
			}
		}
	}

	if res.Frames == 0 && res.FPS > 0 && res.DurationS > 0 {
		res.Frames = int(math.Round(res.FPS * res.DurationS))
	}
	return res, res.Width > 0 || res.DurationS > 0 || res.HasAudio
}

func parseFFprobeRate(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0/0" {
		return 0
	}
	if numStr, denStr, ok := strings.Cut(raw, "/"); ok {
		num, err1 := strconv.ParseFloat(numStr, 64)
		den, err2 := strconv.ParseFloat(denStr, 64)
		if err1 == nil && err2 == nil && den > 0 && num > 0 {
			fps := num / den
			if fps <= 1000 {
				return math.Round(fps*1000) / 1000
			}
		}
		return 0
	}
	if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 && v <= 1000 {
		return math.Round(v*1000) / 1000
	}
	return 0
}

func probeImagePureGo(path string) (int, int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()

	if cfg, _, err := image.DecodeConfig(f); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		return cfg.Width, cfg.Height, true
	}

	// Fallback pure-Go WebP header dimension reader (VP8 / VP8L / VP8X).
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, 0, false
	}
	buf := make([]byte, 40)
	n, _ := io.ReadFull(f, buf)
	return parseWebPDimensions(buf[:n])
}

func parseWebPDimensions(b []byte) (int, int, bool) {
	if len(b) < 20 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0, false
	}
	chunk := string(b[12:16])
	switch chunk {
	case "VP8X":
		if len(b) < 30 {
			return 0, 0, false
		}
		w := 1 + (int(b[24]) | (int(b[25]) << 8) | (int(b[26]) << 16))
		h := 1 + (int(b[27]) | (int(b[28]) << 8) | (int(b[29]) << 16))
		return w, h, w > 0 && h > 0
	case "VP8L":
		if len(b) < 25 || b[20] != 0x2F {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(b[21:25])
		w := int(bits&0x3FFF) + 1
		h := int((bits>>14)&0x3FFF) + 1
		return w, h, w > 0 && h > 0
	case "VP8 ":
		if len(b) < 30 || b[23] != 0x9D || b[24] != 0x01 || b[25] != 0x2A {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(b[26:28]) & 0x3FFF)
		h := int(binary.LittleEndian.Uint16(b[28:30]) & 0x3FFF)
		return w, h, w > 0 && h > 0
	default:
		return 0, 0, false
	}
}
