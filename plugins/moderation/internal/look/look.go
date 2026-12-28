// Package look 从图片里找二维码，并把图片缩小，给识图的模型看。
package look

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // 能打开的格式
	"image/jpeg"
	_ "image/png" // 能打开的格式
	"os"

	"github.com/makiuchi-d/gozxing"
	multi "github.com/makiuchi-d/gozxing/multi/qrcode"
	"github.com/makiuchi-d/gozxing/qrcode"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // 能打开的格式
)

const (
	// maxPixels 挡住解开以后特别大的图片。
	maxPixels = 25_000_000
	// side 是给模型看的图片最长的一边，字还看得清。
	side = 1024
)

// ErrTooLarge 表示图片太大，没有看。
var ErrTooLarge = errors.New("图片太大")

// Picture 是看过的图片。
type Picture struct {
	// Codes 是里面的二维码写的内容。
	Codes []string
	small image.Image
}

// Open 打开一张图片，找出二维码。
func Open(path string) (out Picture, err error) {
	// 图片来自陌生人，解码的库遇到坏数据时可能崩溃。
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("图片打不开：%v", r)
		}
	}()
	f, err := os.Open(path)
	if err != nil {
		return out, err
	}
	defer f.Close()
	info, _, err := image.DecodeConfig(f)
	if err != nil {
		return out, err
	}
	if info.Width <= 0 || info.Height <= 0 || info.Width > maxPixels/info.Height {
		return out, ErrTooLarge
	}
	if _, err := f.Seek(0, 0); err != nil {
		return out, err
	}
	full, _, err := image.Decode(f)
	if err != nil {
		return out, err
	}
	out.small = shrink(full, side)
	if out.Codes = codes(out.small); len(out.Codes) == 0 && out.small != full {
		out.Codes = codes(shrink(full, 2*side)) // 二维码只占一小块时，缩小以后认不出来
	}
	return out, nil
}

// DataURL 是缩小以后的图片。
func (p Picture) DataURL() (string, error) {
	var out bytes.Buffer
	if err := jpeg.Encode(&out, p.small, &jpeg.Options{Quality: 75}); err != nil {
		return "", err
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), nil
}

func shrink(src image.Image, most int) image.Image {
	b := src.Bounds()
	long := max(b.Dx(), b.Dy())
	if long <= most {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(b.Dx()*most/long, 1), max(b.Dy()*most/long, 1)))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst
}

func codes(src image.Image) (out []string) {
	bitmap, err := gozxing.NewBinaryBitmapFromImage(src)
	if err != nil {
		return nil
	}
	hints := map[gozxing.DecodeHintType]any{gozxing.DecodeHintType_TRY_HARDER: true}
	if list, err := multi.NewQRCodeMultiReader().DecodeMultiple(bitmap, hints); err == nil {
		for _, r := range list {
			out = append(out, r.GetText())
		}
	}
	if len(out) == 0 {
		if r, err := qrcode.NewQRCodeReader().Decode(bitmap, hints); err == nil {
			out = append(out, r.GetText())
		}
	}
	return out
}
