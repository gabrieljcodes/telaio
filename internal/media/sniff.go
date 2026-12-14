package media

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var ErrUnsupportedMediaFormat = errors.New("unsupported media format")

// DetectMediaType validates magic bytes strictly against an allowlist of image, video, and audio
// formats. HTML, SVG, scripts, documents, archives, and executables are always rejected.
func DetectMediaType(header []byte) (mediaType, mimeType, ext string, err error) {
	if len(header) < 4 {
		return "", "", "", fmt.Errorf("%w: file too short", ErrUnsupportedMediaFormat)
	}

	// PNG: 89 50 4E 47 0D 0A 1A 0A
	if len(header) >= 8 && bytes.Equal(header[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}) {
		return "image", "image/png", ".png", nil
	}

	// JPEG: FF D8 FF
	if header[0] == 0xFF && header[1] == 0xD8 && header[2] == 0xFF {
		return "image", "image/jpeg", ".jpg", nil
	}

	// RIFF containers: WebP or WAV
	if len(header) >= 12 && bytes.Equal(header[:4], []byte("RIFF")) {
		fourcc := string(header[8:12])
		switch fourcc {
		case "WEBP":
			return "image", "image/webp", ".webp", nil
		case "WAVE":
			return "audio", "audio/wav", ".wav", nil
		}
	}

	// ISO BMFF (MP4 / MOV / M4A): bytes 4..8 == "ftyp"
	if len(header) >= 12 && bytes.Equal(header[4:8], []byte("ftyp")) {
		brand := string(header[8:12])
		switch brand {
		case "M4A ", "M4B ", "M4P ", "mp4a":
			return "audio", "audio/mp4", ".m4a", nil
		case "qt  ":
			return "video", "video/quicktime", ".mov", nil
		default:
			if isPrintableASCII4(header[8:12]) {
				return "video", "video/mp4", ".mp4", nil
			}
		}
	}

	// EBML (Matroska / WebM): 1A 45 DF A3
	if bytes.Equal(header[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		scanLen := len(header)
		if scanLen > 256 {
			scanLen = 256
		}
		if bytes.Contains(bytes.ToLower(header[:scanLen]), []byte("webm")) {
			return "video", "video/webm", ".webm", nil
		}
		return "video", "video/x-matroska", ".mkv", nil
	}

	// FLAC: "fLaC"
	if bytes.Equal(header[:4], []byte("fLaC")) {
		return "audio", "audio/flac", ".flac", nil
	}

	// Ogg: "OggS"
	if bytes.Equal(header[:4], []byte("OggS")) {
		return "audio", "audio/ogg", ".ogg", nil
	}

	// MP3: ID3v2 tag or valid MPEG frame sync
	if bytes.Equal(header[:3], []byte("ID3")) {
		return "audio", "audio/mpeg", ".mp3", nil
	}
	if header[0] == 0xFF && (header[1]&0xE0) == 0xE0 &&
		(header[1]&0x18) != 0x08 && // MPEG version != reserved
		(header[1]&0x06) != 0x00 && // Layer != reserved
		(header[2]&0xF0) != 0xF0 && // Bitrate != bad
		(header[2]&0x0C) != 0x0C { // Sample rate != reserved
		return "audio", "audio/mpeg", ".mp3", nil
	}

	return "", "", "", ErrUnsupportedMediaFormat
}

// DetectFile reads the leading bytes of path and identifies its media type via magic bytes.
func DetectFile(path string) (mediaType, mimeType, ext string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", "", err
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, rerr := io.ReadFull(f, buf)
	if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
		return "", "", "", rerr
	}
	return DetectMediaType(buf[:n])
}

// SafeMIMEForAsset returns a strict allowlisted Content-Type for serving media files.
// It never returns text/html, image/svg+xml, or executable script MIME types.
func SafeMIMEForAsset(mediaType, relPath string) string {
	switch strings.ToLower(filepath.Ext(relPath)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".wav":
		return "audio/wav"
	case ".flac":
		return "audio/flac"
	case ".ogg":
		return "audio/ogg"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	}
	switch mediaType {
	case "image":
		return "image/png"
	case "video":
		return "video/mp4"
	case "audio":
		return "audio/mpeg"
	default:
		return "application/octet-stream"
	}
}

func isPrintableASCII4(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		if b[i] < 0x20 || b[i] > 0x7E {
			return false
		}
	}
	return true
}
