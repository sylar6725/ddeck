package dd

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ddeck/internal/disk"
)

// Status is the state of a copy.
type Status int

const (
	Running Status = iota
	Done
	Failed
	Canceled
)

// Phase is the step a job is in.
type Phase int

const (
	PhaseCopy Phase = iota
	PhaseVerify
)

// VerifyState is the outcome of a verification.
type VerifyState int

const (
	VerifyNone     VerifyState = iota // not run
	VerifyOK                          // identical
	VerifyMismatch                    // differs at VerifyAt
	VerifyFailed                      // could not compare (VerifyErr)
	VerifyCanceled
)

// ProgressMsg is sent for every progress update of dd or of a verification.
type ProgressMsg struct {
	ID         int
	Bytes      int64
	Elapsed    float64
	ReadErrors int
}

// DoneMsg is sent when dd ends.
type DoneMsg struct {
	ID         int
	Err        error
	ReadErrors int
	SHA256     string // backup only
}

// VerifyDoneMsg is sent when a verification ends.
type VerifyDoneMsg struct {
	ID         int
	MismatchAt int64 // -1 when identical
	Err        error
}

// Job is one copy. Its state fields are only changed by the UI loop
// (Apply/Finish/…); the processes only talk through messages.
type Job struct {
	ID   int
	Src  disk.Disk
	Dst  disk.Disk
	Plan Plan

	Status     Status
	Phase      Phase
	Bytes      int64
	Total      int64
	Speed      float64 // bytes/s, smoothed
	Started    time.Time
	Ended      time.Time
	Err        string
	ReadErrors int
	SHA256     string

	Verify      bool // verify once the copy is done
	VerifyState VerifyState
	VerifyAt    int64
	VerifyErr   string
	CopyTime    time.Duration // duration of the copy itself, kept during verification

	canceled    atomic.Bool // also read by the copy goroutine
	lastBytes   int64
	lastElapsed float64
	cancel      context.CancelFunc
	done        chan struct{}
}

// NewJob prepares a copy.
func NewJob(id int, src, dst disk.Disk, plan Plan) *Job {
	return &Job{ID: id, Src: src, Dst: dst, Plan: plan, Total: src.Size, done: make(chan struct{})}
}

var (
	progressRe  = regexp.MustCompile(`^(\d+) bytes .*copied, ([\d.]+) s`)
	readErrorRe = regexp.MustCompile(`^(gnu)?dd: error reading`) // gnudd prefixes its own name
)

// ParseProgress extracts bytes copied and seconds elapsed from a dd line.
func ParseProgress(line string) (int64, float64, bool) {
	m := progressRe.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return 0, 0, false
	}
	b, err1 := strconv.ParseInt(m[1], 10, 64)
	s, err2 := strconv.ParseFloat(m[2], 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return b, s, true
}

// IsReadError is true for the line dd prints for each unreadable block.
func IsReadError(line string) bool { return readErrorRe.MatchString(strings.TrimSpace(line)) }

// scanCRLF splits on \r and \n (dd rewrites its progress line with \r).
func scanCRLF(data []byte, atEOF bool) (int, []byte, error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func interruptible(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

// Start runs the copy; send receives ProgressMsg, then one final DoneMsg.
func (j *Job) Start(send func(any)) error {
	ctx, cancel := context.WithCancel(context.Background())
	p := j.Plan
	ddCmd := interruptible(ctx, ddName(), p.Args...)
	ddErr, err := ddCmd.StderrPipe()
	if err != nil {
		cancel()
		return err
	}

	var (
		zstd     *exec.Cmd
		zstdErr  bytes.Buffer
		out      *os.File      // backup: the image file
		ddOut    io.ReadCloser // backup: dd's stdout
		pipeR    *os.File      // compressed restore: zstd → dd
		pipeW    *os.File
		cleanups []func()
	)
	fail := func(err error) error {
		for _, c := range cleanups {
			c()
		}
		cancel()
		return err
	}

	switch {
	case p.Mode == Backup:
		if out, err = os.OpenFile(p.Image, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644); err != nil {
			return fail(err)
		}
		cleanups = append(cleanups, func() { out.Close() })
		if ddOut, err = ddCmd.StdoutPipe(); err != nil {
			return fail(err)
		}
		if p.Compressed {
			zstd = interruptible(ctx, "zstd", zstdCompressArgs(p.Size)...)
			zstd.Stdout, zstd.Stderr = out, &zstdErr
		}
	case p.Mode == Restore && p.Compressed:
		if pipeR, pipeW, err = os.Pipe(); err != nil {
			return fail(err)
		}
		cleanups = append(cleanups, func() { pipeR.Close(); pipeW.Close() })
		zstd = interruptible(ctx, "zstd", "-dc", "-q", p.Image)
		zstd.Stdout, zstd.Stderr = pipeW, &zstdErr
		ddCmd.Stdin = pipeR
	}

	var zstdIn io.WriteCloser
	if zstd != nil && p.Mode == Backup {
		if zstdIn, err = zstd.StdinPipe(); err != nil {
			return fail(err)
		}
	}
	if zstd != nil {
		if err := zstd.Start(); err != nil {
			return fail(fmt.Errorf("zstd: %w", err))
		}
	}
	if err := ddCmd.Start(); err != nil {
		if zstd != nil {
			zstd.Process.Kill()
			zstd.Wait()
		}
		return fail(err)
	}
	if pipeW != nil { // the children hold their own copies
		pipeW.Close()
		pipeR.Close()
	}
	j.cancel = cancel
	j.Started = time.Now()
	j.Status = Running

	// Backup: dd's output goes through a hash on its way to the file or to zstd.
	var (
		copyWG  sync.WaitGroup
		copyErr error
		sum     string
	)
	if p.Mode == Backup {
		copyWG.Add(1)
		go func() {
			defer copyWG.Done()
			h := sha256.New()
			var dst io.Writer = out
			if zstdIn != nil {
				dst = zstdIn
			}
			// Keep exactly the disk size: conv=sync may pad the last block.
			_, copyErr = io.CopyN(io.MultiWriter(dst, h), ddOut, p.Size)
			if errors.Is(copyErr, io.EOF) {
				copyErr = errors.New("dd stopped before the end of the disk")
			}
			io.Copy(io.Discard, ddOut) // padding, or what is left after an error
			if zstdIn != nil {
				zstdIn.Close()
			}
			if copyErr == nil {
				sum = hex.EncodeToString(h.Sum(nil)) // hash of the disk data, before compression
			}
		}()
	}

	go func() {
		defer close(j.done)
		defer cancel()
		var tail []string
		readErrors := 0
		sc := bufio.NewScanner(ddErr)
		sc.Split(scanCRLF)
		for sc.Scan() {
			line := sc.Text()
			if b, s, ok := ParseProgress(line); ok {
				send(ProgressMsg{ID: j.ID, Bytes: b, Elapsed: s, ReadErrors: readErrors})
				continue
			}
			if IsReadError(line) {
				readErrors++
				continue
			}
			if l := strings.TrimSpace(line); l != "" && !strings.Contains(l, "records") {
				tail = append(tail, l)
				if len(tail) > 3 {
					tail = tail[1:]
				}
			}
		}
		copyWG.Wait()
		err := ddCmd.Wait()
		if err != nil && len(tail) > 0 {
			err = errors.New(strings.Join(tail, " | "))
		}
		if err == nil && len(p.Tail) > 0 && ctx.Err() == nil {
			n, terr := runTail(ctx, p.Tail)
			readErrors += n
			err = terr
		}
		if zstd != nil {
			if zerr := zstd.Wait(); zerr != nil && err == nil {
				msg := strings.TrimSpace(zstdErr.String())
				if msg == "" {
					msg = zerr.Error()
				}
				err = errors.New("zstd: " + msg)
			}
		}
		if err == nil && copyErr != nil {
			err = copyErr
		}
		if out != nil {
			if serr := out.Sync(); serr != nil && err == nil {
				err = serr
			}
			out.Close()
		}
		if p.Mode == Backup {
			info := ImageInfo{
				Src: j.Src, Plan: p, Started: j.Started, Ended: time.Now(),
				SHA256: sum, ReadErrors: readErrors, Complete: err == nil && !j.isCanceled(),
			}
			if err != nil {
				info.Err = err.Error()
			}
			if werr := WriteImageInfo(InfoPath(p.Image), info); werr != nil && err == nil {
				err = fmt.Errorf("info file: %w", werr)
			}
		}
		send(DoneMsg{ID: j.ID, Err: err, ReadErrors: readErrors, SHA256: sum})
	}()
	return nil
}

func (j *Job) isCanceled() bool { return j.canceled.Load() }

// runTail copies the end of the disk (see Plan.Tail); it returns the read errors.
func runTail(ctx context.Context, args []string) (int, error) {
	cmd := interruptible(ctx, ddName(), args...)
	out, err := cmd.CombinedOutput()
	readErrors := 0
	var msgs []string
	for _, l := range strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' || r == '\r' }) {
		switch l = strings.TrimSpace(l); {
		case IsReadError(l):
			readErrors++
		case l != "" && !strings.Contains(l, "records"):
			msgs = append(msgs, l)
		}
	}
	if err != nil && len(msgs) > 0 {
		err = errors.New(strings.Join(msgs, " | "))
	}
	return readErrors, err
}

// Apply records progress (called from the UI).
func (j *Job) Apply(m ProgressMsg) {
	if m.Elapsed > j.lastElapsed && m.Bytes >= j.lastBytes {
		inst := float64(m.Bytes-j.lastBytes) / (m.Elapsed - j.lastElapsed)
		if j.Speed == 0 {
			j.Speed = inst
		} else {
			j.Speed = 0.3*inst + 0.7*j.Speed
		}
	}
	j.Bytes, j.lastBytes, j.lastElapsed = m.Bytes, m.Bytes, m.Elapsed
	if m.ReadErrors > j.ReadErrors {
		j.ReadErrors = m.ReadErrors
	}
}

// Finish records the end of dd (called from the UI).
func (j *Job) Finish(m DoneMsg) {
	j.Ended = time.Now()
	j.ReadErrors, j.SHA256 = m.ReadErrors, m.SHA256
	switch {
	case j.canceled.Load():
		j.Status = Canceled
	case m.Err != nil:
		j.Status = Failed
		j.Err = m.Err.Error()
	default:
		j.Status = Done
		if j.Bytes < j.Total {
			j.Bytes = j.Total
		}
	}
	j.CopyTime = j.Elapsed()
}

// Fail marks a copy that could not start.
func (j *Job) Fail(err error) {
	j.Status, j.Err, j.Started, j.Ended = Failed, err.Error(), time.Now(), time.Now()
	close(j.done)
}

// Cancel interrupts the running step (SIGINT to dd, or stops the verification).
func (j *Job) Cancel() {
	if j.Status == Running && j.cancel != nil {
		j.canceled.Store(true)
		j.cancel()
	}
}

// Wait waits for the running step to end, at most d.
func (j *Job) Wait(d time.Duration) {
	select {
	case <-j.done:
	case <-time.After(d):
	}
}

// Percent returns the progress between 0 and 1.
func (j *Job) Percent() float64 {
	if j.Total <= 0 {
		return 0
	}
	p := float64(j.Bytes) / float64(j.Total)
	if p > 1 {
		p = 1
	}
	return p
}

// ETA estimates the time left (0 if unknown).
func (j *Job) ETA() time.Duration {
	if j.Speed <= 0 || j.Bytes >= j.Total {
		return 0
	}
	return time.Duration(float64(j.Total-j.Bytes) / j.Speed * float64(time.Second))
}

// Elapsed returns the duration of the current step.
func (j *Job) Elapsed() time.Duration {
	if j.Started.IsZero() {
		return 0
	}
	if !j.Ended.IsZero() {
		return j.Ended.Sub(j.Started)
	}
	return time.Since(j.Started)
}

// Syncing is true when everything is copied but dd still flushes buffers (conv=fsync).
func (j *Job) Syncing() bool {
	return j.Status == Running && j.Phase == PhaseCopy && j.Bytes >= j.Total
}

// Running is true while dd or a verification runs.
func (j *Job) Running() bool { return j.Status == Running }

// CanVerify is true for a finished, successful copy.
func (j *Job) CanVerify() bool { return j.Status == Done }
