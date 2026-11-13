package a

import (
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
)

type myErr struct{}

func (*myErr) Error() string { return "x" }

func bad(w io.Writer, err error, me *myErr, l *slog.Logger) {
	_ = fmt.Sprintf("failed: %v", err)    // want `error value passed to fmt.Sprintf`
	_ = fmt.Sprint(err)                   // want `error value passed to fmt.Sprint`
	_ = fmt.Sprintln("x", me)             // want `error value passed to fmt.Sprintln`
	fmt.Println(err)                      // want `error value passed to fmt.Println`
	_, _ = fmt.Fprintf(w, "%s", err)      // want `error value passed to fmt.Fprintf`
	log.Printf("x %v", err)               // want `error value passed to log.Printf`
	slog.Info("scan", "err", err)         // want `error value passed to slog.Info`
	l.Warn("scan", "err", err)            // want `error value passed to slog.Warn`
	_ = slog.Any("err", err)              // want `error value passed to slog.Any`
	slog.Error("scan", slog.Any("e", me)) // want `error value passed to slog.Any`
}

func good(w io.Writer, err error, n int) error {
	_ = fmt.Sprintf("count %d", n)
	_, _ = fmt.Fprintln(w, "done")
	slog.Info("scan", "count", n)
	_ = errors.Is(err, io.EOF)
	_ = fmt.Sprint(nil)
	return fmt.Errorf("scan: %w", err)
}
