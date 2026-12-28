package redact

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// photo 是左边红、右边蓝的图。
func photo(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{200, 0, 0, 255}
			if x >= w/2 {
				c = color.RGBA{0, 0, 200, 255}
			}
			m.Set(x, y, c)
		}
	}
	return m
}

func TestJPEG(t *testing.T) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, photo(64, 32), nil); err != nil {
		t.Fatal(err)
	}
	plain := b.Bytes()
	exif := func(turn byte) []byte {
		body := append([]byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00"), turn, 0, 0, 0, 0, 0, 0)
		body = append(body, "GPS 30.25,120.16"...)
		seg := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(body)+2))
		return append(append(append([]byte{0xff, 0xd8}, seg...), body...), plain[2:]...)
	}
	got, mime, _, err := Media(append(exif(1), exif(1)...))
	if err != nil || mime != "image/jpeg" || bytes.Contains(got, []byte("GPS")) {
		t.Fatalf("位置信息还在：%v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Error("不用转正时画面不该重新压缩")
	}
	got, _, _, err = Media(exif(6))
	if err != nil {
		t.Fatal(err)
	}
	m, err := jpeg.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	// 顺时针转 90 度以后，原来的左边在上面。
	if m.Bounds().Dx() != 32 || m.Bounds().Dy() != 64 {
		t.Fatal(m.Bounds())
	}
	if r, _, b, _ := m.At(16, 5).RGBA(); r < b {
		t.Error("方向反了")
	}
}

func TestPNGAndShrink(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, photo(3000, 1000)); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	text := []byte("tEXtLocation\x00Hangzhou")
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(text)-4))
	chunk = binary.BigEndian.AppendUint32(append(chunk, text...), crc32.ChecksumIEEE(text))
	data = append(append(append([]byte{}, data[:33]...), chunk...), data[33:]...)
	got, _, ext, err := Media(data)
	if err != nil || ext != ".png" || bytes.Contains(got, []byte("Hangzhou")) || !bytes.Equal(got, b.Bytes()) {
		t.Fatalf("没有清掉文字：%v", err)
	}
	small, err := Shrink(got, 1600, 200<<10)
	if err != nil || len(small) > 200<<10 {
		t.Fatal(len(small), err)
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(small))
	if err != nil || c.Width != 1600 || c.Height != 533 {
		t.Fatal(c, err)
	}
}

func TestVideo(t *testing.T) {
	box := func(name string, body ...byte) []byte {
		return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(body)+8)), name...), body...)
	}
	trak := box("trak", append(box("tkhd", 1, 2), box("udta", []byte("cam")...)...)...)
	moov := box("moov", append(append(box("mvhd", 0), trak...), box("udta", []byte("+30.25+120.16/")...)...)...)
	data := append(append(box("ftyp", []byte("isom0000")...), moov...), box("mdat", 9, 9)...)
	got, mime, _, err := Media(data)
	if err != nil || mime != "video/mp4" || len(got) != len(data) {
		t.Fatal(mime, err)
	}
	if bytes.Contains(got, []byte("+30.25")) || bytes.Contains(got, []byte("cam")) || !bytes.Contains(got, []byte("tkhd")) {
		t.Errorf("%q", got)
	}
	if !bytes.Contains(data, []byte("+30.25")) {
		t.Error("改动了传进来的数据")
	}
}

func TestRejects(t *testing.T) {
	for _, v := range []string{"", "<svg onload=alert(1)>", "\xff\xd8\xff\xe1\xff\xff", "\x89PNG\r\n\x1a\n\xff\xff\xff\xffIHDR", "RIFF\x00\x00\x00\x00WEBPEXIF\xff\xff\xff\x7f", "\x00\x00\x00\x18ftypheic0000", "\x00\x00\x00\x10ftypisom0000\x00\x00\x00\x01moov"} {
		if _, _, _, err := Media([]byte(v)); !errors.Is(err, ErrFormat) {
			t.Errorf("接受了 %q：%v", v, err)
		}
	}
}
