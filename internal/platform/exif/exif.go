// Package exif đọc metadata tối thiểu (ngày giờ, GPS, máy ảnh, kích thước) từ JPEG bằng stdlib.
package exif

import (
	"encoding/binary"
	"strings"
	"time"
)

type Metadata struct {
	TakenAt     *time.Time
	Camera      string
	Width       int
	Height      int
	Lat         *float64
	Lon         *float64
	Orientation int
}

// ParseJPEG đọc APP1 Exif nếu có. data có thể chỉ là phần đầu file (ví dụ 512 KiB).
// loc dùng để diễn giải ngày giờ khi EXIF không có OffsetTimeOriginal.
func ParseJPEG(data []byte, loc *time.Location) Metadata {
	var md Metadata
	if loc == nil {
		loc = time.UTC
	}
	tiffData := findExifTIFF(data)
	if tiffData == nil {
		return md
	}
	t, ok := newTIFF(tiffData)
	if !ok {
		return md
	}
	ifd0 := t.readIFD(t.ifd0Offset)
	if len(ifd0) == 0 {
		return md
	}
	makeVal := t.getASCII(ifd0, 0x010F)
	modelVal := t.getASCII(ifd0, 0x0110)
	md.Orientation = int(t.getUint(ifd0, 0x0112))
	dateTime := t.getASCII(ifd0, 0x0132)
	md.Camera = truncate(strings.TrimSpace(strings.Join(nonEmpty(makeVal, modelVal), " ")), 120)

	dateStr := ""
	offsetStr := ""
	if exifPtr := t.getUint(ifd0, 0x8769); exifPtr != 0 {
		exifIFD := t.readIFD(exifPtr)
		dateStr = t.getASCII(exifIFD, 0x9003)
		offsetStr = t.getASCII(exifIFD, 0x9010)
		md.Width = int(t.getUint(exifIFD, 0xA002))
		md.Height = int(t.getUint(exifIFD, 0xA003))
	}
	if dateStr == "" {
		dateStr = dateTime
	}
	md.TakenAt = parseExifTime(dateStr, offsetStr, loc)

	if gpsPtr := t.getUint(ifd0, 0x8825); gpsPtr != 0 {
		gpsIFD := t.readIFD(gpsPtr)
		latRef := strings.ToUpper(t.getASCII(gpsIFD, 0x0001))
		lonRef := strings.ToUpper(t.getASCII(gpsIFD, 0x0003))
		if lat, ok := t.getRationals3(gpsIFD, 0x0002); ok && (latRef == "N" || latRef == "S") {
			v := lat[0] + lat[1]/60 + lat[2]/3600
			if latRef == "S" {
				v = -v
			}
			if v >= -90 && v <= 90 {
				md.Lat = &v
			}
		}
		if lon, ok := t.getRationals3(gpsIFD, 0x0004); ok && (lonRef == "E" || lonRef == "W") {
			v := lon[0] + lon[1]/60 + lon[2]/3600
			if lonRef == "W" {
				v = -v
			}
			if v >= -180 && v <= 180 {
				md.Lon = &v
			}
		}
	}
	return md
}

func findExifTIFF(data []byte) []byte {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil
	}
	pos := 2
	for pos+2 <= len(data) {
		if data[pos] != 0xFF {
			return nil
		}
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos >= len(data) {
			return nil
		}
		marker := data[pos]
		pos++
		if marker == 0xD9 || marker == 0xDA { // EOI / SOS
			return nil
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}
		if pos+2 > len(data) {
			return nil
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			return nil
		}
		payload := data[pos+2 : pos+segLen]
		if marker == 0xE1 && len(payload) >= 6 && string(payload[:6]) == "Exif\x00\x00" {
			return payload[6:]
		}
		pos += segLen
	}
	return nil
}

type tiffReader struct {
	b          []byte
	bo         binary.ByteOrder
	ifd0Offset uint32
}

type ifdEntry struct {
	typ   uint16
	count uint32
	raw   [4]byte
}

func newTIFF(b []byte) (*tiffReader, bool) {
	if len(b) < 8 {
		return nil, false
	}
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return nil, false
	}
	if bo.Uint16(b[2:4]) != 42 {
		return nil, false
	}
	off := bo.Uint32(b[4:8])
	if off < 8 || int(off)+2 > len(b) {
		return nil, false
	}
	return &tiffReader{b: b, bo: bo, ifd0Offset: off}, true
}

func (t *tiffReader) readIFD(offset uint32) map[uint16]ifdEntry {
	out := map[uint16]ifdEntry{}
	off := int(offset)
	if off < 0 || off+2 > len(t.b) {
		return out
	}
	n := int(t.bo.Uint16(t.b[off : off+2]))
	if n <= 0 || n > 512 {
		return out
	}
	start := off + 2
	if start+n*12 > len(t.b) {
		return out
	}
	for i := 0; i < n; i++ {
		e := start + i*12
		tag := t.bo.Uint16(t.b[e : e+2])
		typ := t.bo.Uint16(t.b[e+2 : e+4])
		count := t.bo.Uint32(t.b[e+4 : e+8])
		var raw [4]byte
		copy(raw[:], t.b[e+8:e+12])
		out[tag] = ifdEntry{typ: typ, count: count, raw: raw}
	}
	return out
}

func (t *tiffReader) entryData(e ifdEntry) ([]byte, bool) {
	if e.count > 4096 {
		return nil, false
	}
	unit := typeSize(e.typ)
	if unit == 0 {
		return nil, false
	}
	total := int(e.count) * unit
	if total <= 4 {
		return e.raw[:total], true
	}
	off := int(t.bo.Uint32(e.raw[:]))
	if off < 0 || off+total > len(t.b) {
		return nil, false
	}
	return t.b[off : off+total], true
}

func typeSize(typ uint16) int {
	switch typ {
	case 1, 2, 6, 7: // BYTE, ASCII, SBYTE, UNDEFINED
		return 1
	case 3, 8: // SHORT, SSHORT
		return 2
	case 4, 9, 11: // LONG, SLONG, FLOAT
		return 4
	case 5, 10, 12: // RATIONAL, SRATIONAL, DOUBLE
		return 8
	}
	return 0
}

func (t *tiffReader) getASCII(m map[uint16]ifdEntry, tag uint16) string {
	e, ok := m[tag]
	if !ok || (e.typ != 2 && e.typ != 7) {
		return ""
	}
	b, valid := t.entryData(e)
	if !valid {
		return ""
	}
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	return strings.TrimSpace(string(b))
}

func (t *tiffReader) getUint(m map[uint16]ifdEntry, tag uint16) uint32 {
	e, ok := m[tag]
	if !ok {
		return 0
	}
	b, valid := t.entryData(e)
	if !valid || len(b) == 0 {
		return 0
	}
	switch e.typ {
	case 3: // SHORT
		if len(b) >= 2 {
			return uint32(t.bo.Uint16(b[:2]))
		}
	case 4: // LONG
		if len(b) >= 4 {
			return t.bo.Uint32(b[:4])
		}
	case 1: // BYTE
		return uint32(b[0])
	}
	return 0
}

func (t *tiffReader) getRationals3(m map[uint16]ifdEntry, tag uint16) ([3]float64, bool) {
	var out [3]float64
	e, ok := m[tag]
	if !ok || e.typ != 5 || e.count != 3 {
		return out, false
	}
	b, valid := t.entryData(e)
	if !valid || len(b) < 24 {
		return out, false
	}
	for i := 0; i < 3; i++ {
		num := t.bo.Uint32(b[i*8 : i*8+4])
		den := t.bo.Uint32(b[i*8+4 : i*8+8])
		if den == 0 {
			return out, false
		}
		out[i] = float64(num) / float64(den)
	}
	return out, true
}

func parseExifTime(dateStr, offsetStr string, loc *time.Location) *time.Time {
	dateStr = strings.TrimSpace(dateStr)
	offsetStr = strings.TrimSpace(offsetStr)
	if dateStr == "" || strings.HasPrefix(dateStr, "0000") {
		return nil
	}
	var t time.Time
	var err error
	if len(offsetStr) == 6 && (offsetStr[0] == '+' || offsetStr[0] == '-') {
		t, err = time.Parse("2006:01:02 15:04:05 -07:00", dateStr+" "+offsetStr)
	} else {
		t, err = time.ParseInLocation("2006:01:02 15:04:05", dateStr, loc)
	}
	if err != nil {
		return nil
	}
	if t.Year() < 1900 || t.Year() > 2100 {
		return nil
	}
	return &t
}

func nonEmpty(vals ...string) []string {
	var out []string
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
