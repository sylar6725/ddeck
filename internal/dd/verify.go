package dd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"ddeck/internal/disk"
)

// openData opens the disk data of one end of a copy: the device, the raw
// image file, or the output of zstd for a compressed image.
func openData(ctx context.Context, d disk.Disk) (io.ReadCloser, error) {
	if d.Compressed() {
		cmd := exec.CommandContext(ctx, "zstd", "-dc", "-q", d.Path)
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("zstd: %w", err)
		}
		return &cmdReader{ReadCloser: out, cmd: cmd}, nil
	}
	f, err := os.Open(d.Path)
	if err != nil {
		return nil, err
	}
	dropCache(f) // read what is on the disk, not what is still in memory
	return f, nil
}

type cmdReader struct {
	io.ReadCloser
	cmd *exec.Cmd
}

func (c *cmdReader) Close() error {
	c.ReadCloser.Close()
	c.cmd.Process.Kill()
	c.cmd.Wait()
	return nil
}

// StartVerify compares the first Total bytes of source and destination
// (called from the UI). It sends ProgressMsg, then one VerifyDoneMsg.
func (j *Job) StartVerify(send func(any)) {
	ctx, cancel := context.WithCancel(context.Background())
	j.cancel = cancel
	j.canceled.Store(false)
	j.done = make(chan struct{})
	j.Status, j.Phase, j.VerifyState = Running, PhaseVerify, VerifyNone
	j.VerifyAt, j.VerifyErr = 0, ""
	j.Bytes, j.lastBytes, j.lastElapsed, j.Speed = 0, 0, 0, 0
	j.Started, j.Ended = time.Now(), time.Time{}

	go func() {
		defer close(j.done)
		defer cancel()
		at, err := compare(ctx, j.Src, j.Dst, j.Total, j.Plan.BS, func(n int64, el float64) {
			send(ProgressMsg{ID: j.ID, Bytes: n, Elapsed: el})
		})
		send(VerifyDoneMsg{ID: j.ID, MismatchAt: at, Err: err})
	}()
}

// compare reads total bytes from both ends; it returns the offset of the first
// differing block (-1 if identical).
func compare(ctx context.Context, src, dst disk.Disk, total, bs int64, progress func(int64, float64)) (int64, error) {
	if bs <= 0 {
		bs = 4 << 20
	}
	a, err := openData(ctx, src)
	if err != nil {
		return -1, err
	}
	defer a.Close()
	b, err := openData(ctx, dst)
	if err != nil {
		return -1, err
	}
	defer b.Close()

	start := time.Now()
	last := start
	bufA, bufB := make([]byte, bs), make([]byte, bs)
	var done int64
	for done < total {
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
		n := bs
		if total-done < n {
			n = total - done
		}
		if _, err := io.ReadFull(a, bufA[:n]); err != nil {
			return -1, fmt.Errorf("source: %w", err)
		}
		if _, err := io.ReadFull(b, bufB[:n]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return done, nil // destination shorter than the source
			}
			return -1, fmt.Errorf("destination: %w", err)
		}
		if !bytes.Equal(bufA[:n], bufB[:n]) {
			for i := int64(0); i < n; i++ {
				if bufA[i] != bufB[i] {
					return done + i, nil
				}
			}
		}
		done += n
		if now := time.Now(); now.Sub(last) >= 500*time.Millisecond || done == total {
			last = now
			progress(done, now.Sub(start).Seconds())
		}
	}
	return -1, nil
}

// FinishVerify records the end of a verification (called from the UI).
// The copy itself succeeded, so the job stays Done whatever the result.
func (j *Job) FinishVerify(m VerifyDoneMsg) {
	j.Ended = time.Now()
	j.Status, j.Phase = Done, PhaseCopy
	switch {
	case j.canceled.Load():
		j.VerifyState = VerifyCanceled
	case m.Err != nil:
		j.VerifyState, j.VerifyErr = VerifyFailed, m.Err.Error()
	case m.MismatchAt >= 0:
		j.VerifyState, j.VerifyAt = VerifyMismatch, m.MismatchAt
	default:
		j.VerifyState = VerifyOK
		j.Bytes = j.Total
	}
}

// Verifying is true while a verification runs.
func (j *Job) Verifying() bool { return j.Status == Running && j.Phase == PhaseVerify }
