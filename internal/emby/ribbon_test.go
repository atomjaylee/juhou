package emby

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestClassifyDiscRibbon(t *testing.T) {
	cases := []struct {
		path string
		name string
		want string
	}{
		{"/原盘/异形：契约 (2017) 2160p-ULTRAHD-Blu-ray.iso.strm", "异形：契约", Ribbon4K},
		{"/原盘/Zootopia.2.2025.4K.Dolby.Vision.iso.strm", "疯狂动物城2", Ribbon4K},
		{"/原盘/Movie.UHD.BDMV.iso", "Movie", Ribbon4K},
		{"/原盘/卡罗尔.HDR10.HEVC.TrueHD.5.1-BHYS@OurBits.iso.strm", "卡罗尔", Ribbon4K},
		{"/原盘/亲切的金子.HEVC.SDR.DTS-HD.MA5.1-BHYS@OurBits.iso.strm", "亲切的金子", Ribbon4K},
		{"/原盘/孤狼之血2.2021.Blu-ray.1080p.AVC.iso.strm", "孤狼之血2", RibbonBluRay},
		{"/原盘/Saw.IV.2007.1080p.HEVC.Blu-ray.iso.strm", "电锯惊魂4", RibbonBluRay},
	}
	for _, tc := range cases {
		if got := ClassifyDiscRibbon(tc.path, tc.name); got != tc.want {
			t.Errorf("ClassifyDiscRibbon(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func makeSyntheticPoster(w, h int, bg color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92})
	return buf.Bytes()
}

func TestStampAndDetectRibbon(t *testing.T) {
	// Light gray poster: untagged
	raw := makeSyntheticPoster(600, 900, color.RGBA{200, 195, 190, 255})
	if got := DetectExistingRibbonFromBytes(raw); got != "" {
		t.Fatalf("expected untagged poster to return empty, got %q", got)
	}

	// Solid black top poster (no white logo): must NOT false-positive as 4K
	darkSky := makeSyntheticPoster(600, 900, color.RGBA{16, 16, 16, 255})
	if got := DetectExistingRibbonFromBytes(darkSky); got != "" {
		t.Fatalf("dark untagged poster false positive: got %q", got)
	}

	// Solid blue top poster (no white logo): must NOT false-positive as Blu-ray
	blueSky := makeSyntheticPoster(600, 900, color.RGBA{12, 85, 160, 255})
	if got := DetectExistingRibbonFromBytes(blueSky); got != "" {
		t.Fatalf("blue untagged poster false positive: got %q", got)
	}

	// Stamp 4K ULTRA HD and verify detection
	stamped4k, ct4k, err := StampPosterRibbon(raw, Ribbon4K)
	if err != nil {
		t.Fatalf("StampPosterRibbon(4k) error: %v", err)
	}
	if ct4k != "image/png" {
		t.Fatalf("expected image/png, got %q", ct4k)
	}
	if got := DetectExistingRibbonFromBytes(stamped4k); got != Ribbon4K {
		t.Fatalf("DetectExistingRibbon(stamped4k) = %q, want %q", got, Ribbon4K)
	}

	// Stamp Blu-ray Disc and verify detection
	stampedBD, ctBD, err := StampPosterRibbon(raw, RibbonBluRay)
	if err != nil {
		t.Fatalf("StampPosterRibbon(bluray) error: %v", err)
	}
	if ctBD != "image/png" {
		t.Fatalf("expected image/png, got %q", ctBD)
	}
	if got := DetectExistingRibbonFromBytes(stampedBD); got != RibbonBluRay {
		t.Fatalf("DetectExistingRibbon(stampedBD) = %q, want %q", got, RibbonBluRay)
	}
}

func TestRejectOversizedPosterBeforeDecode(t *testing.T) {
	raw := makeSyntheticPoster(100, 100, color.RGBA{})
	// Keep only the JPEG header. Pixel limits must be enforced before reading the scan.
	i := bytes.Index(raw, []byte{0xff, 0xc0})
	if i < 0 {
		t.Fatal("missing JPEG size")
	}
	for _, size := range [][2]uint16{{4000, 6000}, {16000, 120}, {120, 16000}} {
		binary.BigEndian.PutUint16(raw[i+5:], size[1])
		binary.BigEndian.PutUint16(raw[i+7:], size[0])
		if _, _, err := StampPosterRibbon(raw[:bytes.Index(raw, []byte{0xff, 0xda})+14], Ribbon4K); !errors.Is(err, ErrPosterTooLarge) {
			t.Errorf("%v: %v", size, err)
		}
	}
}
