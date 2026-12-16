//go:build !windows

package cli

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

func watchTermResize(ctx context.Context, sizeFn func() (int, int, error)) <-chan [2]int {
	ch := make(chan [2]int, 4)
	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGWINCH)

	go func() {
		defer close(ch)
		defer signal.Stop(sigCh)
		for {
			select {
			case <-ctx.Done():
				return
			case <-sigCh:
				cols, rows, err := sizeFn()
				if err == nil && cols > 0 && rows > 0 {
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
