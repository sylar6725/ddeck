// Package dd chooses dd's options and runs copies while following their progress.
package dd

import (
	"fmt"
	"strconv"
	"strings"

	"ddeck/internal/disk"
)

// Mode is what a copy does.
type Mode int

const (
	DiskToDisk Mode = iota
	Backup          // disk → image file
	Restore         // image file → disk
)

// Plan is the dd command chosen for a copy.
type Plan struct {
	Mode       Mode
	Args       []string // dd arguments
	Tail       []string // disk copy: second dd for the end of the disk, see Optimize
	BS         int64
	Desc       string // short explanation, e.g. "NVMe→USB bs=4M direct"
	Image      string // image file (Backup, Restore)
	Compressed bool   // the image is zstd-compressed
	Size       int64  // bytes of disk data copied
}

const mib = 1 << 20

// Optimize picks block size and flags from the kind of both ends.
// The slower disk sets the block size; an image file never does.
func Optimize(src, dst disk.Disk) Plan {
	sk, dk := src.Kind(), dst.Kind()
	slow := sk
	if dk < slow {
		slow = dk
	}

	var bs int64
	switch slow {
	case disk.KindNVMe, disk.KindImage:
		bs = 16 * mib
	case disk.KindSSD:
		bs = 8 * mib
	default: // HDD, USB, SD/MMC, loop
		bs = 4 * mib
	}

	sec := max64(max64(src.PhySec, dst.PhySec), max64(src.LogSec, dst.LogSec))
	if sec > 0 && bs%sec != 0 {
		bs = (bs/sec + 1) * sec
	}

	p := Plan{BS: bs, Size: src.Size}
	switch {
	case dst.IsImage():
		p.Mode, p.Image, p.Compressed = Backup, dst.Path, dst.Compressed()
	case src.IsImage():
		p.Mode, p.Image, p.Compressed = Restore, src.Path, src.Compressed()
	}

	// Input: a disk is read with noerror,sync so that bad sectors do not stop the copy.
	args := []string{}
	if !(p.Mode == Restore && p.Compressed) { // compressed restore: dd reads zstd's output
		args = append(args, "if="+src.Path)
	}
	if p.Mode != Backup { // backup: dd writes to ddeck, which hashes and stores
		args = append(args, "of="+dst.Path)
	}
	args = append(args, "bs="+FormatBS(bs))

	iflags := []string{"fullblock"}
	// Direct read only between fast disks: keeps the page cache clean.
	if fast(sk) && (fast(dk) || dk == disk.KindImage) && !src.IsImage() {
		iflags = append(iflags, "direct")
	}
	args = append(args, "iflag="+strings.Join(iflags, ","))

	var conv []string
	if !src.IsImage() {
		conv = append(conv, "noerror", "sync")
	}
	if !dst.IsImage() {
		args = append(args, "oflag=direct") // progress follows real writes, not the cache
		conv = append(conv, "fsync")
	}
	if len(conv) > 0 {
		args = append(args, "conv="+strings.Join(conv, ","))
	}
	// conv=sync pads a short last block with zeros up to bs. When the disk size is
	// not a multiple of bs, that would write past the end of a disk of the same
	// size: copy the full blocks first, then the rest sector by sector.
	// (A backup goes through ddeck, which keeps exactly Size bytes.)
	if p.Mode == DiskToDisk && src.Size%bs != 0 {
		n := src.Size / bs
		args = append(args, "count="+strconv.FormatInt(n, 10))
		sec := max64(512, max64(src.LogSec, dst.LogSec))
		if (src.Size-n*bs)%sec != 0 {
			sec = 512
		}
		off := n * bs / sec
		p.Tail = []string{
			"if=" + src.Path, "of=" + dst.Path, "bs=" + strconv.FormatInt(sec, 10),
			"skip=" + strconv.FormatInt(off, 10), "seek=" + strconv.FormatInt(off, 10),
			"count=" + strconv.FormatInt((src.Size-n*bs)/sec, 10),
			"oflag=direct", "conv=noerror,sync,fsync", "status=noxfer",
		}
	}
	args = append(args, "status=progress")
	p.Args = args

	desc := fmt.Sprintf("%s→%s bs=%s", sk, dk, FormatBS(bs))
	if !dst.IsImage() || len(iflags) > 1 {
		desc += " direct"
	}
	if p.Compressed {
		desc += " zstd"
	}
	p.Desc = desc
	return p
}

func fast(k disk.Kind) bool { return k == disk.KindNVMe || k == disk.KindSSD }

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// FormatBS writes a block size the way dd expects it (16M, 512K, 4096…).
func FormatBS(bs int64) string {
	switch {
	case bs%mib == 0:
		return fmt.Sprintf("%dM", bs/mib)
	case bs%1024 == 0:
		return fmt.Sprintf("%dK", bs/1024)
	}
	return fmt.Sprintf("%d", bs)
}

// zstdCompressArgs compresses stdin to stdout; the size goes into the header.
func zstdCompressArgs(size int64) []string {
	return []string{"-T0", "-q", "-c", "--stream-size=" + strconv.FormatInt(size, 10)}
}

// Command returns the readable command line (pipes included).
func (p Plan) Command() string {
	bin := ddName()
	dd := bin + " " + strings.Join(p.Args, " ")
	switch {
	case p.Mode == Backup && p.Compressed:
		return dd + " | zstd " + strings.Join(zstdCompressArgs(p.Size), " ") + " > " + p.Image
	case p.Mode == Backup:
		return dd + " > " + p.Image
	case p.Mode == Restore && p.Compressed:
		return "zstd -dc " + p.Image + " | " + dd
	case len(p.Tail) > 0:
		return dd + " && " + bin + " " + strings.Join(p.Tail, " ")
	}
	return dd
}
