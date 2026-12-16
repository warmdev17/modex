//go:build windows

package cli

import (
	"context"
	"time"
)

func watchTermResize(ctx context.Context, sizeFn func() (int, int, error)) <-chan [2]int {
	ch := make(chan [2]int, 4)
	go func() {
		defer close(ch)
		lastCols, lastRows, _ := sizeFn()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cols, rows, err := sizeFn()
				if err == nil && cols > 0 && rows > 0 && (cols != lastCols || rows != lastRows) {
					lastCols, lastRows = cols, rows
					select {
					case ch <- [2]int{cols, rows}:
					default:
					}
				}
			}
		}
	}()
	return ch
}
