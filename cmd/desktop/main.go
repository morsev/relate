//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"

	"relate/internal/api"
	"relate/internal/storage"
	webassets "relate/web"
)

var (
	dwmapi                  = syscall.NewLazyDLL("dwmapi.dll")
	user32                  = syscall.NewLazyDLL("user32.dll")
	gdi32                   = syscall.NewLazyDLL("gdi32.dll")
	procDwmSetWindowAttr    = dwmapi.NewProc("DwmSetWindowAttribute")
	procCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	procSetClassLongPtrW    = user32.NewProc("SetClassLongPtrW")
	procCreateIconFromResEx = user32.NewProc("CreateIconFromResourceEx")
	procSendMessageW        = user32.NewProc("SendMessageW")
)

func main() {
	store, err := storage.NewStore(storage.DefaultDir())
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	apiSrv := api.NewServer(store)
	defer apiSrv.Close()

	staticFS, err := fs.Sub(webassets.FS, ".")
	if err != nil {
		log.Fatalf("static fs: %v", err)
	}
	fileServer := http.FileServer(http.FS(staticFS))

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if apiSrv.ServeAPI(w, r) {
			return
		}
		if r.URL.Path == "/main.wasm" {
			w.Header().Set("Content-Type", "application/wasm")
		}
		fileServer.ServeHTTP(w, r)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	go func() {
		_ = http.Serve(ln, mux)
	}()

	url := fmt.Sprintf("http://%s/", ln.Addr().String())
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "Relate",
			Width:  1360,
			Height: 860,
			Center: true,
		},
	})
	if w == nil {
		log.Fatal("failed to initialize WebView2 window")
	}
	defer w.Destroy()

	hwnd := uintptr(w.Window())
	applyDarkWindowChrome(hwnd)
	applyGeometricIcon(hwnd)

	w.Navigate(url)
	w.Run()
}

func applyDarkWindowChrome(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	const (
		dwmwaUseImmersiveDarkMode = 20
		dwmwaBorderColor          = 34
		dwmwaCaptionColor         = 35
		gclpHbrBackground         = -10
		colorBg0A0A0A             = 0x000A0A0A
		colorBorder1E1E1E         = 0x001E1E1E
	)
	brush, _, _ := procCreateSolidBrush.Call(colorBg0A0A0A)
	if brush != 0 {
		idx := gclpHbrBackground
		procSetClassLongPtrW.Call(hwnd, uintptr(idx), brush)
	}
	dark := uint32(1)
	border := uint32(colorBorder1E1E1E)
	caption := uint32(colorBg0A0A0A)
	procDwmSetWindowAttr.Call(hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&dark)), 4)
	procDwmSetWindowAttr.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&border)), 4)
	procDwmSetWindowAttr.Call(hwnd, dwmwaCaptionColor, uintptr(unsafe.Pointer(&caption)), 4)
}

func applyGeometricIcon(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	const wmSetIcon = 0x0080
	for _, spec := range []struct {
		size   int
		wparam uintptr
	}{
		{32, 0}, // ICON_SMALL
		{48, 1}, // ICON_BIG
	} {
		pngData := renderRelateIconPNG(spec.size)
		if len(pngData) == 0 {
			continue
		}
		hIcon, _, _ := procCreateIconFromResEx.Call(
			uintptr(unsafe.Pointer(&pngData[0])),
			uintptr(len(pngData)),
			1,
			0x00030000,
			uintptr(spec.size),
			uintptr(spec.size),
			0,
		)
		if hIcon != 0 {
			procSendMessageW.Call(hwnd, wmSetIcon, spec.wparam, hIcon)
		}
	}
}

// renderRelateIconPNG rasterizes the original Relate mark (two staggered entity slabs linked by a vector bridge).
func renderRelateIconPNG(size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	bg := color.RGBA{0x12, 0x12, 0x12, 0xFF}
	fg := color.RGBA{0xF0, 0xF0, 0xF0, 0xFF}
	amber := color.RGBA{0xD4, 0x9A, 0x6A, 0xFF}
	slate := color.RGBA{0x6B, 0x9A, 0xC4, 0xFF}
	s := float64(size) / 32.0

	sdfRoundRect := func(px, py, cx, cy, hw, hh, r float64) float64 {
		qx := math.Abs(px-cx) - (hw - r)
		qy := math.Abs(py-cy) - (hh - r)
		return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
	}

	distToSeg := func(px, py, ax, ay, bx, by float64) float64 {
		vx, vy := bx-ax, by-ay
		wx, wy := px-ax, py-ay
		t := (wx*vx + wy*vy) / (vx*vx + vy*vy)
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		return math.Hypot(px-(ax+t*vx), py-(ay+t*vy))
	}

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var rSum, gSum, bSum, aSum float64
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					ux := (float64(x) + (float64(sx)+0.5)/4.0) / s
					uy := (float64(y) + (float64(sy)+0.5)/4.0) / s

					if sdfRoundRect(ux, uy, 16, 16, 14.5, 14.5, 7.5) > 0 {
						continue
					}
					c := bg
					// Diagonal relational link
					if distToSeg(ux, uy, 20.0, 11.2, 12.0, 20.8) <= 1.15 {
						c = slate
					}
					// Top-left & bottom-right entity slabs
					if sdfRoundRect(ux, uy, 13.25, 11.2, 6.75, 3.0, 3.0) <= 0 ||
						sdfRoundRect(ux, uy, 18.75, 20.8, 6.75, 3.0, 3.0) <= 0 {
						c = fg
					}
					// Amber PK & Slate FK nodes
					if math.Hypot(ux-20.0, uy-11.2) <= 2.3 {
						c = amber
					} else if math.Hypot(ux-12.0, uy-20.8) <= 2.3 {
						c = slate
					}

					rSum += float64(c.R)
					gSum += float64(c.G)
					bSum += float64(c.B)
					aSum += 255.0
				}
			}
			if aSum <= 0 {
				continue
			}
			img.SetRGBA(x, y, color.RGBA{
				uint8(rSum / 16.0),
				uint8(gSum / 16.0),
				uint8(bSum / 16.0),
				uint8(aSum / 16.0),
			})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	_ = binary.LittleEndian
	return buf.Bytes()
}
