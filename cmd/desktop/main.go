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

// renderRelateIconPNG rasterizes the minimalist monochrome geometric Relate mark (circle + rounded wedge).
func renderRelateIconPNG(size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	bg := color.RGBA{0x14, 0x14, 0x14, 0xFF}
	fg := color.RGBA{0xF2, 0xF2, 0xF2, 0xFF}
	s := float64(size) / 32.0

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			// 4x4 supersampling for crisp antialiased edges.
			var covBg, covFg float64
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					ux := (float64(x) + (float64(sx)+0.5)/4.0) / s
					uy := (float64(y) + (float64(sy)+0.5)/4.0) / s

					// Rounded square background (r=7)
					qx := math.Abs(ux-16) - 9
					qy := math.Abs(uy-16) - 9
					dBg := math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - 7
					if dBg <= 0 {
						covBg += 1.0 / 16.0
					}

					// Upper-left circle (11.6, 11.6, r=5.1)
					inCircle := math.Hypot(ux-11.6, uy-11.6) <= 5.1

					// Lower-right rounded triangular wedge
					// Triangle vertices: (24.4, 10.6), (24.4, 24.4), (10.6, 24.4) inset by corner rounding r=1.8
					inWedge := ux <= 24.4 && uy <= 24.4 && (ux+uy) >= 31.8 &&
						roundedCornerOK(ux, uy, 24.4-2.2, 24.4-2.2, 2.2) &&
						math.Hypot(ux-11.6, uy-11.6) >= 7.1 // clean negative-space diagonal separation
					if inCircle || inWedge {
						covFg += 1.0 / 16.0
					}
				}
			}
			if covBg <= 0 {
				continue
			}
			r := float64(bg.R)*(1-covFg) + float64(fg.R)*covFg
			g := float64(bg.G)*(1-covFg) + float64(fg.G)*covFg
			b := float64(bg.B)*(1-covFg) + float64(fg.B)*covFg
			a := 255.0 * covBg
			img.SetRGBA(x, y, color.RGBA{uint8(r), uint8(g), uint8(b), uint8(a)})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	_ = binary.LittleEndian
	return buf.Bytes()
}

func roundedCornerOK(x, y, cx, cy, r float64) bool {
	if x > cx && y > cy {
		return math.Hypot(x-cx, y-cy) <= r
	}
	return true
}
