package exif

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

type ifdSpec struct {
	tag   uint16
	typ   uint16
	count uint32
	data  []byte // <= 4 bytes inline, otherwise placed in data area
}

// buildTIFF dựng một TIFF little-endian nhỏ với IFD0, Exif IFD và GPS IFD để test parser.
func buildTestJPEG(t *testing.T) []byte {
	t.Helper()
	const (
		makeStr  = "TestCam\x00"
		modelStr = "X1\x00"
		dateStr  = "2024:03:15 10:30:00\x00"
		offStr   = "+07:00\x00"
	)
	rational := func(n, d uint32) []byte {
		b := make([]byte, 8)
		binary.LittleEndian.PutUint32(b[0:4], n)
		binary.LittleEndian.PutUint32(b[4:8], d)
		return b
	}
	lat := append(append(rational(21, 1), rational(1, 1)...), rational(40, 1)...)
	lon := append(append(rational(105, 1), rational(50, 1)...), rational(3, 1)...)

	// Bố cục: header 8 byte | IFD0 (5 entry) | Exif IFD (4 entry) | GPS IFD (4 entry) | data area
	const (
		ifd0Off = 8
		ifd0Len = 2 + 5*12 + 4
		exifOff = ifd0Off + ifd0Len
		exifLen = 2 + 4*12 + 4
		gpsOff  = exifOff + exifLen
		gpsLen  = 2 + 4*12 + 4
		dataOff = gpsOff + gpsLen
	)
	data := []byte{}
	addData := func(b []byte) uint32 {
		off := uint32(dataOff + len(data))
		data = append(data, b...)
		return off
	}
	makeOff := addData([]byte(makeStr))
	dateOff := addData([]byte(dateStr))
	offOff := addData([]byte(offStr))
	latOff := addData(lat)
	lonOff := addData(lon)

	writeIFD := func(buf []byte, off int, entries []ifdSpec) {
		binary.LittleEndian.PutUint16(buf[off:off+2], uint16(len(entries)))
		for i, e := range entries {
			p := off + 2 + i*12
			binary.LittleEndian.PutUint16(buf[p:p+2], e.tag)
			binary.LittleEndian.PutUint16(buf[p+2:p+4], e.typ)
			binary.LittleEndian.PutUint32(buf[p+4:p+8], e.count)
			if len(e.data) <= 4 {
				copy(buf[p+8:p+12], e.data)
			} else {
				binary.LittleEndian.PutUint32(buf[p+8:p+12], binary.LittleEndian.Uint32(e.data[:4]))
			}
		}
		binary.LittleEndian.PutUint32(buf[off+2+len(entries)*12:off+2+len(entries)*12+4], 0)
	}
	u32 := func(v uint32) []byte {
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, v)
		return b
	}
	u16 := func(v uint16) []byte {
		b := make([]byte, 2)
		binary.LittleEndian.PutUint16(b, v)
		return b
	}
	// Với dữ liệu > 4 byte, data chứa offset thật; helper dưới đây nhận offset trực tiếp.
	offBytes := func(off uint32) []byte {
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, off)
		return b
	}

	buf := make([]byte, dataOff+len(data))
	copy(buf[0:2], "II")
	binary.LittleEndian.PutUint16(buf[2:4], 42)
	binary.LittleEndian.PutUint32(buf[4:8], ifd0Off)
	writeIFD(buf, ifd0Off, []ifdSpec{
		{tag: 0x010F, typ: 2, count: uint32(len(makeStr)), data: offBytes(makeOff)},
		{tag: 0x0110, typ: 2, count: uint32(len(modelStr)), data: []byte(modelStr)},
		{tag: 0x0112, typ: 3, count: 1, data: u16(1)},
		{tag: 0x8769, typ: 4, count: 1, data: u32(exifOff)},
		{tag: 0x8825, typ: 4, count: 1, data: u32(gpsOff)},
	})
	writeIFD(buf, exifOff, []ifdSpec{
		{tag: 0x9003, typ: 2, count: uint32(len(dateStr)), data: offBytes(dateOff)},
		{tag: 0x9010, typ: 2, count: uint32(len(offStr)), data: offBytes(offOff)},
		{tag: 0xA002, typ: 4, count: 1, data: u32(4032)},
		{tag: 0xA003, typ: 4, count: 1, data: u32(3024)},
	})
	writeIFD(buf, gpsOff, []ifdSpec{
		{tag: 0x0001, typ: 2, count: 2, data: []byte("N\x00")},
		{tag: 0x0002, typ: 5, count: 3, data: offBytes(latOff)},
		{tag: 0x0003, typ: 2, count: 2, data: []byte("E\x00")},
		{tag: 0x0004, typ: 5, count: 3, data: offBytes(lonOff)},
	})
	copy(buf[dataOff:], data)

	payload := append([]byte("Exif\x00\x00"), buf...)
	out := []byte{0xFF, 0xD8, 0xFF, 0xE1}
	segLen := len(payload) + 2
	out = append(out, byte(segLen>>8), byte(segLen))
	out = append(out, payload...)
	out = append(out, 0xFF, 0xD9)
	return out
}

func TestParseJPEG(t *testing.T) {
	jpeg := buildTestJPEG(t)
	loc := time.FixedZone("ICT", 7*3600)
	md := ParseJPEG(jpeg, loc)
	if md.TakenAt == nil {
		t.Fatal("TakenAt is nil")
	}
	want := time.Date(2024, 3, 15, 10, 30, 0, 0, time.FixedZone("", 7*3600))
	if !md.TakenAt.Equal(want) {
		t.Fatalf("TakenAt = %v, want %v", md.TakenAt, want)
	}
	if md.Camera != "TestCam X1" {
		t.Fatalf("Camera = %q", md.Camera)
	}
	if md.Width != 4032 || md.Height != 3024 {
		t.Fatalf("dims = %dx%d", md.Width, md.Height)
	}
	if md.Lat == nil || md.Lon == nil {
		t.Fatalf("GPS missing: lat=%v lon=%v", md.Lat, md.Lon)
	}
	wantLat := 21.0 + 1.0/60.0 + 40.0/3600.0
	wantLon := 105.0 + 50.0/60.0 + 3.0/3600.0
	if math.Abs(*md.Lat-wantLat) > 1e-9 || math.Abs(*md.Lon-wantLon) > 1e-9 {
		t.Fatalf("GPS = %v,%v want %v,%v", *md.Lat, *md.Lon, wantLat, wantLon)
	}
}

func TestParseJPEGNoExif(t *testing.T) {
	// JPEG tối giản không có APP1.
	data := []byte{0xFF, 0xD8, 0xFF, 0xD9}
	md := ParseJPEG(data, time.UTC)
	if md.TakenAt != nil || md.Camera != "" || md.Lat != nil {
		t.Fatalf("expected zero metadata, got %+v", md)
	}
	if md := ParseJPEG([]byte("not a jpeg"), time.UTC); md.TakenAt != nil {
		t.Fatalf("expected zero metadata for garbage")
	}
}

func TestParseExifTimeNaiveUsesLocation(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	got := parseExifTime("2024:03:15 10:30:00", "", loc)
	if got == nil || !got.Equal(time.Date(2024, 3, 15, 10, 30, 0, 0, loc)) {
		t.Fatalf("got %v", got)
	}
	if parseExifTime("0000:00:00 00:00:00", "", loc) != nil {
		t.Fatal("zero date must be ignored")
	}
}
