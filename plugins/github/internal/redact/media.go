package redact

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"slices"
)

// ErrFormat 表示内容不是能提交到 GitHub 的图片或视频。
var ErrFormat = errors.New("不是支持的图片或视频")

// Media 按内容返回类型和扩展名，并清除各格式中支持清洗的附加信息，不做画面打码。
// WebM 原样返回，调用方必须明确提示元数据未清洗。
func Media(data []byte) (out []byte, mime, ext string, err error) {
	switch {
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		out, err = cleanJPEG(data)
		return out, "image/jpeg", ".jpg", err
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		out, err = cleanPNG(data)
		return out, "image/png", ".png", err
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		out, err = cleanGIF(data)
		return out, "image/gif", ".gif", err
	case len(data) > 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		out, err = cleanWebP(data)
		return out, "image/webp", ".webp", err
	case len(data) > 12 && string(data[4:8]) == "ftyp":
		if slices.Contains([]string{"heic", "heix", "mif1", "msf1", "avif"}, string(data[8:12])) {
			return nil, "", "", ErrFormat
		}
		out = slices.Clone(data)
		if err := cleanMP4(out); err != nil {
			return nil, "", "", err
		}
		if string(data[8:12]) == "qt  " {
			return out, "video/quicktime", ".mov", nil
		}
		return out, "video/mp4", ".mp4", nil
	case http.DetectContentType(data) == "video/webm":
		return data, "video/webm", ".webm", nil
	}
	return nil, "", "", ErrFormat
}

// cleanJPEG 去掉 EXIF、XMP 和注释。照片是靠 EXIF 转正的，先把画面转好。
func cleanJPEG(data []byte) ([]byte, error) {
	out := []byte{0xff, 0xd8}
	turn := 1
	for i := 2; ; {
		if i+2 > len(data) || data[i] != 0xff {
			return nil, ErrFormat
		}
		kind := data[i+1]
		if kind == 0xff { // 填充
			i++
			continue
		}
		if kind == 0xd9 {
			// 结束标记之后可能还藏着另一张图，不要了。
			out = append(out, 0xff, 0xd9)
			break
		}
		if i+4 > len(data) {
			return nil, ErrFormat
		}
		size := int(binary.BigEndian.Uint16(data[i+2:]))
		if size < 2 || i+2+size > len(data) {
			return nil, ErrFormat
		}
		part := data[i : i+2+size]
		switch {
		case kind == 0xe1:
			turn = max(turn, orientation(part[4:]))
		case kind == 0xe0, kind == 0xee, kind == 0xe2 && bytes.HasPrefix(part[4:], []byte("ICC_PROFILE")), kind < 0xe0:
			out = append(out, part...) // JFIF、Adobe 和颜色配置影响显示，要留下
		}
		i += 2 + size
		if kind == 0xda {
			// 后面是画面数据，直到下一个真正的标记。渐进式的图有好几段。
			start := i
			for i+1 < len(data) && (data[i] != 0xff || data[i+1] == 0 || data[i+1] >= 0xd0 && data[i+1] <= 0xd7) {
				i++
			}
			out = append(out, data[start:i]...)
		}
	}
	if turn == 1 {
		return out, nil
	}
	src, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, ErrFormat
	}
	var b bytes.Buffer
	err = jpeg.Encode(&b, rotate(src, turn), &jpeg.Options{Quality: 92})
	return b.Bytes(), err
}

// orientation 读出 EXIF 里的方向，1 到 8，读不出时为 1。
func orientation(b []byte) int {
	b, ok := bytes.CutPrefix(b, []byte("Exif\x00\x00"))
	if !ok || len(b) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if string(b[:2]) == "II" {
		order = binary.LittleEndian
	}
	at := int(order.Uint32(b[4:]))
	if at < 8 || at+2 > len(b) {
		return 1
	}
	n := int(order.Uint16(b[at:]))
	for i := range n {
		e := at + 2 + i*12
		if e+12 > len(b) {
			return 1
		}
		if order.Uint16(b[e:]) == 0x0112 {
			if v := int(order.Uint16(b[e+8:])); v >= 1 && v <= 8 {
				return v
			}
		}
	}
	return 1
}

func rotate(src image.Image, turn int) image.Image {
	r := src.Bounds()
	w, h := r.Dx(), r.Dy()
	flat := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(flat, flat.Bounds(), src, r.Min, draw.Src)
	size := image.Rect(0, 0, w, h)
	if turn >= 5 {
		size = image.Rect(0, 0, h, w)
	}
	out := image.NewRGBA(size)
	for y := range h {
		for x := range w {
			var a, b int
			switch turn {
			case 2:
				a, b = w-1-x, y
			case 3:
				a, b = w-1-x, h-1-y
			case 4:
				a, b = x, h-1-y
			case 5:
				a, b = y, x
			case 6:
				a, b = h-1-y, x
			case 7:
				a, b = h-1-y, w-1-x
			case 8:
				a, b = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(a, b):][:4], flat.Pix[flat.PixOffset(x, y):][:4])
		}
	}
	return out
}

// cleanPNG 只留下显示需要的数据块。
func cleanPNG(data []byte) ([]byte, error) {
	out := slices.Clone(data[:8])
	for i := 8; ; {
		if i+12 > len(data) {
			return nil, ErrFormat
		}
		size := int(binary.BigEndian.Uint32(data[i:]))
		if size < 0 || size > len(data)-i-12 {
			return nil, ErrFormat
		}
		name := string(data[i+4 : i+8])
		if !slices.Contains([]string{"tEXt", "zTXt", "iTXt", "eXIf", "tIME"}, name) {
			out = append(out, data[i:i+12+size]...)
		}
		i += 12 + size
		if name == "IEND" {
			return out, nil
		}
	}
}

// cleanGIF 去掉注释和 XMP 等应用扩展，只保留影响播放的内容。
func cleanGIF(data []byte) ([]byte, error) {
	colors := func(packed byte) int {
		if packed&0x80 == 0 {
			return 0
		}
		return 3 << ((packed & 7) + 1)
	}
	if len(data) < 13 {
		return nil, ErrFormat
	}
	i := 13 + colors(data[10])
	if i >= len(data) {
		return nil, ErrFormat
	}
	out := slices.Clone(data[:i])
	frame := false
	for i < len(data) {
		start := i
		switch data[i] {
		case 0x3b: // trailer
			if !frame {
				return nil, ErrFormat
			}
			return append(out, 0x3b), nil
		case 0x2c: // 图像描述、局部颜色表、LZW 码宽、图像数据
			if len(data)-i < 10 {
				return nil, ErrFormat
			}
			i = gifBlockEnd(data, i+11+colors(data[i+9]))
			frame = true
		case 0x21:
			if len(data)-i < 3 {
				return nil, ErrFormat
			}
			kind := data[i+1]
			i = gifBlockEnd(data, i+2)
			if i < 0 {
				return nil, ErrFormat
			}
			block := data[start:i]
			switch kind {
			case 0xfe: // 注释
				continue
			case 0xff: // 只保留格式完整、不带额外载荷的动画循环设置
				if len(block) != 19 || block[2] != 11 || block[14] != 3 || block[15] != 1 ||
					!slices.Contains([]string{"NETSCAPE2.0", "ANIMEXTS1.0"}, string(block[3:14])) {
					continue
				}
			case 0xf9: // 图形控制
				if len(block) != 8 || block[2] != 4 {
					return nil, ErrFormat
				}
			case 0x01: // 可见文字是画面的一部分，不是注释
				if block[2] != 12 || len(block) < 16 {
					return nil, ErrFormat
				}
			default:
				return nil, ErrFormat
			}
		default:
			return nil, ErrFormat
		}
		if i < 0 {
			return nil, ErrFormat
		}
		out = append(out, data[start:i]...)
	}
	return nil, ErrFormat
}

// gifBlockEnd 跳过以零字节结尾的一串 GIF 子块。
func gifBlockEnd(data []byte, i int) int {
	for i < len(data) {
		n := int(data[i])
		i++
		if n == 0 {
			return i
		}
		i += n
	}
	return -1
}

func cleanWebP(data []byte) ([]byte, error) {
	out := slices.Clone(data[:12])
	for i := 12; i < len(data); {
		if i+8 > len(data) {
			return nil, ErrFormat
		}
		size := int(binary.LittleEndian.Uint32(data[i+4:]))
		end := i + 8 + size + size&1
		if size < 0 || end > len(data)+1 {
			return nil, ErrFormat
		}
		part := data[i:min(end, len(data))]
		switch name := string(part[:4]); {
		case name == "EXIF" || name == "XMP ":
		case name == "VP8X" && size >= 1:
			part = slices.Clone(part)
			part[8] &^= 0x0c // 不再声明有 EXIF 和 XMP
			fallthrough
		default:
			out = append(out, part...)
		}
		i = end
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out, nil
}

// cleanMP4 把 moov 里放附加信息的几个盒子改名为 free，长度不变，里面的内容清零。
func cleanMP4(data []byte) error {
	found := false
	var walk func(b []byte, depth int) error
	walk = func(b []byte, depth int) error {
		for len(b) >= 8 {
			size, head := uint64(binary.BigEndian.Uint32(b)), 8
			switch {
			case size == 1 && len(b) >= 16:
				size, head = binary.BigEndian.Uint64(b[8:]), 16
			case size == 0:
				size = uint64(len(b))
			}
			if size < uint64(head) || size > uint64(len(b)) {
				return ErrFormat
			}
			body := b[head:size]
			switch name := string(b[4:8]); {
			case name == "moov" && depth == 0:
				found = true
				if err := walk(body, 1); err != nil {
					return err
				}
			case name == "trak" && depth == 1:
				if err := walk(body, 2); err != nil {
					return err
				}
			case name == "udta" || name == "meta" || name == "uuid":
				copy(b[4:8], "free")
				clear(body)
			}
			b = b[size:]
		}
		return nil
	}
	if err := walk(data, 0); err != nil {
		return err
	}
	if !found {
		return ErrFormat
	}
	return nil
}

// Shrink 把图片缩到长边不超过 side，编码后不超过 limit 字节，用来在后台显示。
func Shrink(data []byte, side, limit int) ([]byte, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width*config.Height > 50_000_000 {
		return nil, ErrFormat
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrFormat
	}
	for quality := 85; ; {
		small := scale(src, side)
		var b bytes.Buffer
		if err := jpeg.Encode(&b, small, &jpeg.Options{Quality: quality}); err != nil {
			return nil, err
		}
		if b.Len() <= limit || side < 64 {
			return b.Bytes(), nil
		}
		if quality > 60 {
			quality -= 15
		} else {
			side = side * 3 / 4
		}
	}
}

// scale 按面积平均缩小，字还能看清。透明的地方变成白色。
func scale(src image.Image, side int) *image.RGBA {
	r := src.Bounds()
	w, h := r.Dx(), r.Dy()
	flat := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(flat, flat.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), src, r.Min, draw.Over)
	if max(w, h) <= side {
		return flat
	}
	nw, nh := max(1, w*side/max(w, h)), max(1, h*side/max(w, h))
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := range nh {
		y0, y1 := y*h/nh, max((y+1)*h/nh, y*h/nh+1)
		for x := range nw {
			x0, x1 := x*w/nw, max((x+1)*w/nw, x*w/nw+1)
			var sum [3]int
			for sy := y0; sy < y1; sy++ {
				row := flat.Pix[flat.PixOffset(x0, sy) : flat.PixOffset(x1-1, sy)+4]
				for i := 0; i < len(row); i += 4 {
					sum[0] += int(row[i])
					sum[1] += int(row[i+1])
					sum[2] += int(row[i+2])
				}
			}
			n := (y1 - y0) * (x1 - x0)
			p := out.Pix[out.PixOffset(x, y):]
			p[0], p[1], p[2], p[3] = byte(sum[0]/n), byte(sum[1]/n), byte(sum[2]/n), 255
		}
	}
	return out
}
