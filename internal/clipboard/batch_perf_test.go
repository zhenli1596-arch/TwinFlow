package clipboard

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Work only with synthetic files, never the actual system clipboard.
func BenchmarkPackFolder(b *testing.B) {
	for _, n := range []int{1, 32, 128} {
		b.Run(fmt.Sprintf("files%d", n), func(b *testing.B) {
			dir := filepath.Join(b.TempDir(), "work")
			if err := os.Mkdir(dir, 0700); err != nil {
				b.Fatal(err)
			}
			data := make([]byte, 128<<10)
			for j := range n {
				data[0] = byte(j)
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("doc-%d.bin", j)), data, 0600); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			b.SetBytes(int64(len(data) * n))
			for b.Loop() {
				blob := PackBatch([]string{dir}, MaxBatch, true)
				if len(blob) <= n*len(data) {
					b.Fatal("incomplete folder")
				}
			}
		})
	}
}
