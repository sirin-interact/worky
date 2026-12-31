// Package showtest has what the stand-ins of the agents show their user: a
// picture, files that they made, and a text with everything a text can have.
package showtest

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
)

// Picture returns one of some size, as a PNG.
func Picture(width, height int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			m.Set(x, y, color.RGBA{uint8(60 + 150*x/width), 120, uint8(80 + 150*y/height), 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, m); err != nil {
		panic(err) // a buffer takes everything
	}
	return out.Bytes()
}

// Files makes the ones that Text tells of.
func Files(dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "out"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "out", "chart.png"), Picture(640, 360), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "out", "notes.md"), []byte("# Notes\n\nThe sum is $x^2$.\n"), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "out", "report.csv"), []byte("case,sum\none,1\ntwo,4\n"), 0o644)
}

// Text is what an agent says of them.
const Text = `Here is **what came of it**, for $5 to $10.

The sum is $\sum_{i=1}^{n} x_i = \frac{n(n+1)}{2}$ and \(a_1 * b_1 * c_1\).

$$
\int_0^\infty e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}
$$

\[ E = mc^2 \]

` + "```ts\nexport const total = (a: number) => a * 2;\n```" + `

> [!NOTE]
> The numbers are made up.

| Case | Sum |
|---|---|
| one<br>two | $x^2$ |

![The chart](out/chart.png)

See ` + "`out/report.csv`, [the notes](out/notes.md:1) and `out/nothing.png`." + `
`
