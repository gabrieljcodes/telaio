package media

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/telaio/telaio/internal/procguard"
	"github.com/telaio/telaio/internal/security"
)

const MaxThumbDimension = 320

// EnsureThumbnail returns the path to a cached <=320px JPEG thumbnail for mediaID under thumbDir,
// generating it atomically if absent.
func EnsureThumbnail(ctx context.Context, srcPath, mediaType, thumbDir, mediaID string) (string, error) {
	if err := security.ValidateBareAssetName(mediaID); err != nil {
		return "", fmt.Errorf("invalid media id for thumbnail: %w", err)
	}
	if err := os.MkdirAll(thumbDir, 0o755); err != nil {
		return "", fmt.Errorf("create thumb dir: %w", err)
	}
	dst := filepath.Join(thumbDir, mediaID+".jpg")
	if fi, err := os.Stat(dst); err == nil && !fi.IsDir() && fi.Size() > 0 {
		return dst, nil
	}

	tmp := filepath.Join(thumbDir, fmt.Sprintf("%s.%s.tmp.jpg", mediaID, randHex4()))
	defer func() { _ = os.Remove(tmp) }()

	switch mediaType {
	case "image":
		if err := makeImageThumbPureGo(srcPath, tmp); err != nil {
			if ferr := makeFFmpegThumb(ctx, srcPath, tmp, false); ferr != nil {
				if perr := writePlaceholderThumb(tmp, mediaID, "image"); perr != nil {
					return "", perr
				}
			}
		}
	case "video":
		if err := makeFFmpegThumb(ctx, srcPath, tmp, true); err != nil {
			if perr := writePlaceholderThumb(tmp, mediaID, "video"); perr != nil {
				return "", perr
			}
		}
	case "audio":
		if err := writePlaceholderThumb(tmp, mediaID, "audio"); err != nil {
			return "", err
		}
	default:
		if err := writePlaceholderThumb(tmp, mediaID, "generic"); err != nil {
			return "", err
		}
	}

	if err := os.Rename(tmp, dst); err != nil {
		// If another concurrent request raced and already created dst, succeed cleanly.
		if fi, serr := os.Stat(dst); serr == nil && fi.Size() > 0 {
			return dst, nil
		}
		return "", fmt.Errorf("commit thumbnail: %w", err)
	}
	return dst, nil
}

func makeImageThumbPureGo(srcPath, dstPath string) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	src, _, err := image.Decode(f)
	_ = f.Close()
	if err != nil {
		return err
	}

	resized := downscaleImage(src, MaxThumbDimension)
	return encodeJPEGFile(dstPath, resized, 82)
}

func downscaleImage(src image.Image, maxDim int) image.Image {
	b := src.Bounds()
	srcW := b.Dx()
	srcH := b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return src
	}
	dstW, dstH := srcW, srcH
	if srcW > maxDim || srcH > maxDim {
		if srcW >= srcH {
			dstW = maxDim
			dstH = max(1, (srcH*maxDim+srcW/2)/srcW)
		} else {
			dstH = maxDim
			dstW = max(1, (srcW*maxDim+srcH/2)/srcH)
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		sy := b.Min.Y + (y*srcH)/dstH
		for x := 0; x < dstW; x++ {
			sx := b.Min.X + (x*srcW)/dstW
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

func makeFFmpegThumb(ctx context.Context, srcPath, dstPath string, isVideo bool) error {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return err
	}
	runAttempt := func(seek string) error {
		fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		args := []string{"-v", "error", "-y"}
		if seek != "" {
			args = append(args, "-ss", seek)
		}
		args = append(args,
			"-i", srcPath,
			"-vf", fmt.Sprintf("scale='if(gte(iw,ih),min(%d,iw),-2)':'if(gte(iw,ih),-2,min(%d,ih))'", MaxThumbDimension, MaxThumbDimension),
			"-frames:v", "1",
			"-q:v", "4",
			"-f", "image2",
			dstPath,
		)
		cmd := exec.CommandContext(fctx, bin, args...)
		mc := procguard.Wrap(cmd)
		if err := mc.Start(); err != nil {
			return err
		}
		if err := mc.Wait(); err != nil {
			return err
		}
		fi, err := os.Stat(dstPath)
		if err != nil || fi.Size() == 0 {
			return fmt.Errorf("ffmpeg produced empty thumbnail")
		}
		return nil
	}

	if isVideo {
		if err := runAttempt("00:00:00.100"); err == nil {
			return nil
		}
		return runAttempt("")
	}
	return runAttempt("")
}

func writePlaceholderThumb(dstPath, seedStr, kind string) error {
	const w, h = 320, 180
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	bg := color.RGBA{R: 0x0F, G: 0x0F, B: 0x12, A: 0xFF}
	border := color.RGBA{R: 0x22, G: 0x22, B: 0x28, A: 0xFF}
	dot := color.RGBA{R: 0x26, G: 0x26, B: 0x2E, A: 0xFF}
	fg := color.RGBA{R: 0x8A, G: 0x8A, B: 0x93, A: 0xFF}
	accent := color.RGBA{R: 0x4A, G: 0xDE, B: 0x80, A: 0xFF}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x == 0 || y == 0 || x == w-1 || y == h-1 {
				img.SetRGBA(x, y, border)
			} else if x%16 == 0 && y%16 == 0 {
				img.SetRGBA(x, y, dot)
			} else {
				img.SetRGBA(x, y, bg)
			}
		}
	}

	switch kind {
	case "audio":
		hasher := fnv.New32a()
		_, _ = hasher.Write([]byte(seedStr))
		s := hasher.Sum32()
		bars := 28
		barW := 6
		gap := 4
		totalW := bars*barW + (bars-1)*gap
		startX := (w - totalW) / 2
		for i := 0; i < bars; i++ {
			s = s*1664525 + 1013904223
			bh := 18 + int((s>>16)%92)
			x0 := startX + i*(barW+gap)
			y0 := (h - bh) / 2
			c := fg
			if i%5 == 0 {
				c = accent
			}
			for y := y0; y < y0+bh; y++ {
				for x := x0; x < x0+barW; x++ {
					img.SetRGBA(x, y, c)
				}
			}
		}
	case "video":
		// Draw crisp Swiss play triangle centered at (w/2, h/2).
		cx, cy := w/2, h/2
		for dy := -24; dy <= 24; dy++ {
			maxDX := 24 - absInt(dy)
			for dx := -12; dx <= -12+maxDX*3/2; dx++ {
				img.SetRGBA(cx+dx, cy+dy, fg)
			}
		}
	default:
		// Draw minimal technical frame rectangle.
		for y := 54; y <= 126; y++ {
			img.SetRGBA(110, y, fg)
			img.SetRGBA(210, y, fg)
		}
		for x := 110; x <= 210; x++ {
			img.SetRGBA(x, 54, fg)
			img.SetRGBA(x, 126, fg)
		}
	}

	return encodeJPEGFile(dstPath, img, 82)
}

func encodeJPEGFile(dstPath string, img image.Image, quality int) error {
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	encErr := jpeg.Encode(out, img, &jpeg.Options{Quality: quality})
	closeErr := out.Close()
	if encErr != nil {
		return encErr
	}
	return closeErr
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func randHex4() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
