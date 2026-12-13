package gui

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The title lettering is a 45 × 10 pixel grid. # is the main face,
// + the accent. Keep the text available to assistive technology.
var mineGoLetters = [...]string{
	"##.....##.....................++++++.........",
	"###...###....................++++++++........",
	"####.####....................++....++........",
	"##.###.##.##.##.###...#####..++........+++++.",
	"##..#..##.##.###..##.##...##.++.......++...++",
	"##.....##.##.##...##.##...##.++..++++.++...++",
	"##.....##.##.##...##.#######.++....++.++...++",
	"##.....##.##.##...##.##......++....++.++...++",
	"##.....##.##.##...##.##...#..++++++++.++...++",
	"##.....##.##.##...##..#####...++++++...+++++.",
}

func windowTitle() {
	hop := ui.NewAnimated(0, ui.Animation{Duration: pageDuration})
	ui.ButtonBase().Label("MineGo").Style(letteringStyle).OnClick(func() {
		// A single hop on demand. Play settles on the baseline immediately
		// when the desktop requests reduced motion.
		hop.Play([]ui.Keyframe{
			{Value: 0},
			{Value: -3 * letterPixel, At: pageDuration / 2, Ease: ui.EaseOut},
			{Value: 0, At: pageDuration, Ease: ui.EaseIn},
			{Value: -letterPixel, At: pageDuration + hoverDuration/2, Ease: ui.EaseOut},
			{Value: 0, At: pageDuration + hoverDuration, Ease: ui.EaseIn},
		})
	}).Children(func() {
		ui.Box().Style(letterDotStyle, s.Y(hop.Get))
	}).Draw(func(p *ui.Painter, r ui.Rect) {
		// Share physical pixel boundaries between adjoining runs, even
		// on a 125% or 150% display.
		scale := p.Scale()
		snap := func(x float32) float32 { return float32(math.Round(float64(x*scale))) / scale }
		for y, row := range mineGoLetters {
			top := snap(r.Y + float32(y*letterPixel))
			bottom := snap(r.Y + float32((y+1)*letterPixel))
			for x := 0; x < len(row); {
				start := x
				face := row[x]
				for x < len(row) && row[x] == face {
					x++
				}
				if face == '.' {
					continue
				}
				color := onBrand
				if face == '+' {
					color = letterGreen
				}
				left := snap(r.X + float32(start*letterPixel))
				right := snap(r.X + float32(x*letterPixel))
				p.Fill(ui.Rect{X: left, Y: top, W: right - left, H: bottom - top}, color, 0)
			}
		}
	})
}
