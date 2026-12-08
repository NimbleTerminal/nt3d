// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm)

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	nt3dhost "nimbleterminal.dev/nt3d/host"
)

const (
	initialRangeBytes   = 64 << 10  // 64 KiB initial probe covering header + typical root directory
	maxFullArchiveBytes = 256 << 20 // 256 MiB fallback cap when HTTP server ignores Range
	maxOverviewBytes    = 64 << 20  // 64 MiB cap for custom overview image downloads
)

func readParams() params {
	p := params{
		lat:        defaultFocusLat,
		lon:        defaultFocusLon,
		feather:    0.45,
		maxDecodes: 2,
		tileMB:     32,
	}
	flag.Float64Var(&p.lat, "lat", defaultFocusLat, "focus latitude in degrees (-90..90)")
	flag.Float64Var(&p.lon, "lon", defaultFocusLon, "focus longitude in degrees (-180..180)")
	flag.StringVar(&p.surface, "surface", "", "comma-separated surface PMTiles v3 paths or URLs")
	flag.StringVar(&p.ortho, "ortho", "", "comma-separated finer orthoimagery PMTiles v3 paths or URLs (tried first)")
	flag.StringVar(&p.lights, "lights", "", "comma-separated night-lights PMTiles v3 paths or URLs")
	flag.StringVar(&p.overview, "overview", "", "custom equirectangular whole-Earth surface overview image")
	flag.StringVar(&p.lightsOverview, "lights-overview", "", "custom equirectangular whole-Earth night-lights overview image")
	flag.Float64Var(&p.scale, "scale", 0, "render scale in (0, 1] (0 = 1)")
	flag.Float64Var(&p.feather, "feather", 0.45, "outer-edge feather width in [0, 1] for sparse focus tiles (0 = sharp)")
	flag.IntVar(&p.maxDecodes, "decodes", 2, "maximum tiles decoded and uploaded per frame")
	flag.IntVar(&p.tileMB, "tile-mb", 32, "GPU tile cache cap in MiB")
	flag.BoolVar(&p.unlit, "unlit", false, "disable day/night shading and city lights")
	flag.IntVar(&p.frames, "frames", 0, "exit after N frames (0 = run until closed)")
	flag.DurationVar(&p.duration, "duration", 0, "record 30s flight buckets over this duration (e.g. 2m)")
	flag.BoolVar(&p.exit, "exit", false, "exit when -duration completes")
	flag.Parse()
	return p
}

func note(key string, value any) {
	if key != "frames" && key != "deviceLimits" {
		log.Printf("%s: %v", key, value)
	}
}

func show(h *nt3dhost.Host, s stats) {
	alt := fmt.Sprintf("%.0f m", s.AltitudeM)
	if s.AltitudeM >= 10_000 {
		alt = fmt.Sprintf("%.0f km", s.AltitudeM/1000)
	}
	line := fmt.Sprintf("%.0f fps · med %.1f / p95 %.1f / worst %.1f ms · %d missed (%d) · %d×%d · alt %s (%.1fx) · tiles %d (%.1f/%.1f MB, ov %.1f MB) · %d patches · app %.2f ms (upd %.2f, frm %.2f, enc %.2f) · heap %.0f MB",
		s.FPS, s.MedianMs, s.P95Ms, s.WorstMs, s.MissedSlots, s.Window,
		s.Width, s.Height, alt, s.Speed,
		s.TilesResident, s.TileMB, s.PeakTileMB, s.OverviewMB,
		s.Patches, s.CostMs, s.UpdateMs, s.FrameMs, s.EncodeMs, s.HeapMB)
	if s.FootprintMB > 0 {
		line += fmt.Sprintf(" · footprint %.0f MB", s.FootprintMB)
	}
	h.SetTitle("nt3d globe · " + line)
	if s.Frames%600 == 0 {
		log.Print(line)
	}
}

func status(text string) { log.Print(text) }

func send(reason string) { log.Print(reason) }

func fail(err error) { log.Printf("nt3d globe: %v", err) }

func panel(float64, float64, bool, bool) bool { return false }

func onControl(func(string, float64)) {}

func isHTTPURL(ref string) bool {
	return strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://")
}

func fetchBytes(ref string) ([]byte, error) {
	if isHTTPURL(ref) {
		client := &http.Client{Timeout: 30 * time.Second}
		resp, err := client.Get(ref)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("fetching %s: HTTP %d", ref, resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxOverviewBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxOverviewBytes {
			return nil, fmt.Errorf("fetching %s: exceeds %d MiB limit", ref, maxOverviewBytes>>20)
		}
		return data, nil
	}
	data, err := os.ReadFile(ref)
	if err != nil && errors.Is(err, os.ErrNotExist) && !filepath.IsAbs(ref) {
		if dir := nt3dhost.ResourceDir(); dir != "" && dir != "." {
			if b, rerr := os.ReadFile(filepath.Join(dir, ref)); rerr == nil {
				return b, nil
			}
		}
	}
	return data, err
}

func openArchive(ref string) (*pmtilesArchive, bool, error) {
	if isHTTPURL(ref) {
		return openHTTPArchive(ref)
	}
	f, err := os.Open(ref)
	if err != nil && errors.Is(err, os.ErrNotExist) && !filepath.IsAbs(ref) {
		if dir := nt3dhost.ResourceDir(); dir != "" && dir != "." {
			if rf, rerr := os.Open(filepath.Join(dir, ref)); rerr == nil {
				f = rf
				err = nil
			}
		}
	}
	if err != nil {
		return nil, false, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, false, err
	}
	arc, err := openPMTilesReaderAt(f, fi.Size(), f)
	if err != nil {
		_ = f.Close()
		return nil, false, fmt.Errorf("%s: %w", ref, err)
	}
	return arc, false, nil
}

type httpRangeReaderAt struct {
	url    string
	size   int64
	head   []byte
	client *http.Client
}

func openHTTPArchive(url string) (*pmtilesArchive, bool, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", initialRangeBytes-1))
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxFullArchiveBytes+1))
		if err != nil {
			return nil, false, err
		}
		if len(data) > maxFullArchiveBytes {
			return nil, false, fmt.Errorf("%s: server ignored Range and archive exceeds %d MiB", url, maxFullArchiveBytes>>20)
		}
		arc, err := openPMTilesReaderAt(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", url, err)
		}
		return arc, false, nil

	case http.StatusPartialContent:
		head, err := io.ReadAll(io.LimitReader(resp.Body, initialRangeBytes+1))
		if err != nil {
			return nil, false, err
		}
		total := parseContentRangeTotal(resp.Header.Get("Content-Range"))
		if total > 0 && total <= int64(len(head)) {
			arc, err := openPMTilesReaderAt(bytes.NewReader(head[:total]), total, nil)
			if err != nil {
				return nil, false, fmt.Errorf("%s: %w", url, err)
			}
			return arc, false, nil
		}
		ra := &httpRangeReaderAt{
			url:    url,
			size:   total,
			head:   head,
			client: client,
		}
		arc, err := openPMTilesReaderAt(ra, total, nil)
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", url, err)
		}
		return arc, true, nil

	default:
		return nil, false, fmt.Errorf("opening %s: HTTP %d", url, resp.StatusCode)
	}
}

func (r *httpRangeReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if off < 0 {
		return 0, errors.New("pmtiles http: negative offset")
	}
	if off+int64(len(p)) <= int64(len(r.head)) {
		return copy(p, r.head[off:off+int64(len(p))]), nil
	}
	req, err := http.NewRequest(http.MethodGet, r.url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+int64(len(p))-1))
	resp, err := r.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("pmtiles http range %s: HTTP %d", r.url, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusOK {
		if off > 0 {
			if _, err := io.CopyN(io.Discard, resp.Body, off); err != nil {
				return 0, err
			}
		}
	}
	return io.ReadFull(resp.Body, p)
}

func parseContentRangeTotal(hdr string) int64 {
	i := strings.LastIndexByte(hdr, '/')
	if i < 0 || i+1 >= len(hdr) {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(hdr[i+1:]), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
