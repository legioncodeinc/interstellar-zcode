//go:build ignore

// Regenerate with: go run generate_icons.go <output-directory>
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
)

var black = color.RGBA{A: 255}

func main() {
	if len(os.Args) != 2 {
		panic("output directory argument required")
	}
	for _, state := range []string{"starting", "healthy", "degraded", "paused", "offline"} {
		img := image.NewRGBA(image.Rect(0, 0, 22, 22))
		ring(img)
		switch state {
		case "starting":
			dot(img, 11, 3, 1)
		case "healthy":
			dot(img, 11, 11, 2)
		case "degraded":
			line(img, 11, 7, 11, 12)
			dot(img, 11, 15, 1)
		case "paused":
			fill(img, 8, 7, 10, 16)
			fill(img, 12, 7, 14, 16)
		case "offline":
			line(img, 6, 6, 16, 16)
		}
		f, err := os.Create(filepath.Join(os.Args[1], state+".png"))
		if err != nil {
			panic(err)
		}
		if err := png.Encode(f, img); err != nil {
			f.Close()
			panic(err)
		}
		if err := f.Close(); err != nil {
			panic(err)
		}
		fmt.Println(state + ".png")
	}
}

func ring(img *image.RGBA) {
	for y := 0; y < 22; y++ {
		for x := 0; x < 22; x++ {
			dx, dy := float64(x-11), float64(y-11)
			d2 := dx*dx + dy*dy
			if d2 >= 49 && d2 <= 81 {
				img.Set(x, y, black)
			}
		}
	}
}

func line(img *image.RGBA, x0, y0, x1, y1 int) {
	steps := max(abs(x1-x0), abs(y1-y0))
	for i := 0; i <= steps; i++ {
		x := x0 + (x1-x0)*i/steps
		y := y0 + (y1-y0)*i/steps
		fill(img, x-1, y-1, x+2, y+2)
	}
}

func dot(img *image.RGBA, cx, cy, radius int) {
	for y := cy - radius; y <= cy+radius; y++ {
		for x := cx - radius; x <= cx+radius; x++ {
			if (x-cx)*(x-cx)+(y-cy)*(y-cy) <= radius*radius {
				img.Set(x, y, black)
			}
		}
	}
}

func fill(img *image.RGBA, x0, y0, x1, y1 int) {
	for y := max(0, y0); y < min(22, y1); y++ {
		for x := max(0, x0); x < min(22, x1); x++ {
			img.Set(x, y, black)
		}
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
