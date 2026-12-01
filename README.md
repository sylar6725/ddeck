# ddeck — disk cloning with `dd`, in a TUI

🇫🇷 [Version française](README.fr.md)

ddeck is a terminal user interface (Linux) for `dd`:

![ddeck copying a disk: source and destination panels at the top, running copy with progress, speed and ETA at the bottom](screenshot/copy-running.png)

The interface is in English by default. Press `l` (or `F2`) at any time to switch to French and back.

## Why use ddeck instead of plain `dd`?

`dd` is powerful but unforgiving: one typo in `of=` and the wrong disk is wiped, with no warning. ddeck keeps the power of `dd` and adds the safety and comfort it lacks.

- **No device path to type**: you pick disks from a list showing model, size, type (NVMe, SSD, HDD, USB, SD) and serial number. No more mixing up `/dev/sdb` and `/dev/sdc`.
- **Protection against the classic mistake**: swapping source and destination. ddeck looks at what is really on both disks. A source that looks empty, or a destination that holds data, means you must type a confirmation word.
- **Dangerous copies are simply impossible**: the system disk, a mounted disk or a disk that is too small can never be chosen as destination.
- **Good settings, no expertise needed**: block size and flags are chosen for the hardware. Copies are faster than with `dd`'s default 512-byte block, and the data is really written to disk (`conv=fsync`) before ddeck says "done".
- **Real progress**: percentage, speed, time remaining (ETA) and elapsed time, instead of `dd`'s raw byte counter. Because of `oflag=direct`, the progress shows what is really written, not what sits in the cache.
- **Several clones at once**: start a copy, then another one right away, and follow them all in the same window. Disks already in use cannot be selected twice.
- **Verified copies**: on request, ddeck reads both sides again once the copy is done and confirms they are identical, or shows where they differ.
- **Disk images**: save a disk to an `.img` file (compressed with zstd if you want) and restore it later, with a text file describing the original disk next to the image.
- **Bad sectors do not stop the copy**: unreadable blocks are filled with zeros, counted and reported, instead of `dd` giving up halfway.
- **Long copies are safe**: the computer cannot go to sleep while a copy runs, you get a beep and a desktop notification when it ends, and ddeck can power the computer off once every copy is done (`p`). Start it with `--screen` and the copies go on even if the terminal or the SSH connection closes.
- **Clean cancel**: cancel one copy (`x`) without stopping the others. Quitting while copies are running asks first.
- **Transparent**: the exact `dd` command is shown before every copy. You know what will run and can reuse it in a script.
- **Easy to deploy**: one static binary with no dependencies. The target machine only needs `lsblk` and `dd`, which nearly every Linux system already has. Without root, ddeck still runs in read-only mode to look at the disks.
- **English or French**: switch at any time with `l`.

## What it does

- **Three panels**: source at the top left, destination at the top right (the source disk is left out), copies at the bottom. Each copy takes 3 lines: the two disks, the progress bar, then bytes copied, speed, ETA, elapsed time and the options used.
- **Detects** every disk through `lsblk`: SATA, NVMe, USB, SD/MMC and loop devices. Snaps and zram are skipped.
- **Guards against swapping source and destination**: before starting, ddeck reads both disks again. It looks for a partition table and filesystems, and reads raw samples at the start, middle and end of the disk. If the source looks empty, or the destination is not empty, you must type `YES` (or `OUI` in French) to go ahead anyway.
- **Hard blocks that cannot be overridden**: not running as root, destination mounted, destination too small, or destination is the system disk.
- **`dd` options matched to the hardware**: the slower of the two disks sets the block size (see the table below).
- **Several copies at once**: once a copy starts, you are back at source selection. Disks already used by a running copy cannot be selected.
- **Verification**: press `v` in the confirmation dialog to verify after the copy, or `v` on a copy in the Copies panel: while it runs, it queues the verification; once it is done, it verifies it right away. Verifying reads both sides again, so it takes about as long as the copy.
- **Sleep blocked** while copies or verifications run (through `systemd-inhibit`, when available).
- **Power off when done**: press `p` (as root) and the computer powers off once every copy and verification is done. The header tells what will happen: `⏻ stays on when done` or `⏻ powers off when done`. When the last copy ends, a one-minute countdown starts in the header; `p` cancels it, and a verification started meanwhile postpones it. ddeck then quits, unmounts what it mounted, and runs `systemctl poweroff`.
- **End signal**: a terminal beep and a desktop notification (`notify-send`, shown in the session of the user who ran `sudo`). Without a desktop, for example over SSH, only the beep remains.

## Workflow

1. **Source** (top-left panel): pick the disk to copy.
2. **Destination** (top-right panel): pick the disk to overwrite. The system disk, disks that are too small and disks already in use by a copy cannot be selected.

   ![Destination list: the system disk and disks that are too small are marked in red and cannot be selected](screenshot/destination-blocked.png)

   Disks that already hold data are flagged with ⚠, so you see the risk before you pick:

   ![Destination list: disks that contain data are flagged with a warning](screenshot/destination-contains-data.png)

3. **Confirmation**: a summary of both disks, the checks and the chosen `dd` command. Press `Y` to start.

   ![Confirmation dialog: every check passed, with the exact dd command shown](screenshot/confirm-copy.png)

   Minor issues show as a yellow warning but do not stop the copy, for example a mounted source:

   ![Confirmation dialog with a warning: the source is mounted](screenshot/confirm-source-mounted.png)

   When the source looks empty or the destination holds data, ddeck suspects a swap and asks you to type `YES` + Enter:

   ![Swap warning: the source looks empty and the destination contains data, so YES must be typed](screenshot/swap-warning.png)

4. **Copies** (bottom panel): follow the copy. You can start another one right away; it is added below. Press `l` to switch the interface to French:

   ![Two copies running at the same time, interface in French](screenshot/two-copies-fr.png)

## Disk images

The last row of each list opens the image browser, in two steps:

1. **Where?** Each disk is listed with its partitions underneath: mounted ones with their mount point and free space, unmounted ones that ddeck mounts under `/mnt/ddeck/` when you pick them, and the ones it cannot use (swap, LUKS, LVM…) greyed out with the reason. The disk being saved is never offered. Your home folder and `/` are at the bottom.
2. **Which folder?** Only folders (and, for a restore, `.img` / `.img.zst` files) are listed; system folders such as `/proc` or `lost+found` are hidden. Esc goes back to the disks.

- **Destination → 📄 Save to an image file…**: pick a partition, a folder (`N` creates a new one), then **[ Save here ]** or `S`. ddeck unmounts what it mounted by itself at the end of the copy (and when you quit). Empty disks are listed too (no partition, nothing but zeros where ddeck looked): press Enter, then Y, and ddeck creates a GPT table with one ext4 partition over the whole disk (labelled `ddeck`, needs `sfdisk` and `mkfs.ext4`), mounts it and opens it.
- **Name of the image**: `dd-<model>-<YYYYMMDD>.img`, `dd-<source>-<YYYYMMDD>.img` (the device name, e.g. `dd-sda-20261129.img`), or a name of your own.
- **Compression**: ddeck asks whether to compress with zstd (`.img.zst`). Empty space takes almost nothing once compressed. Without zstd installed, the image is not compressed.
- **Info file**: next to the image, `<image>.txt` describes the original disk: model, serial number, size, sectors, partition table and partitions (`lsblk`), the `dd` command, compression, read errors, and the SHA-256 of the disk data (computed during the copy, without reading the image again). If the backup fails or is canceled, it is marked `INCOMPLETE`.
- **Source → 📄 Restore from an image file…**: pick an `.img` or `.img.zst` file (partitions are mounted read-only here). Under the list, a preview shows what the info file says about the selected image: original disk, size, date, complete or not. The confirmation shows what the info file says about the original disk, and asks you to type `YES` if the image is marked incomplete or the destination holds data.

Safety checks for a backup: the image cannot be written on the disk being saved, there must be enough free space (for a compressed image, ddeck only warns), and overwriting an existing file needs `YES`.

## Bad sectors

ddeck runs `dd` with `conv=noerror,sync`: when a block cannot be read, `dd` goes on and writes zeros in its place. The copy ends as `⚠ Done, N read errors`, and the info file of an image records the count.

The trade-off: `dd` replaces the whole block, so one bad sector can zero up to `bs` bytes (4 MB for a hard disk). A verification after such a copy will report a difference, which is expected. For a failing disk, prefer [`ddrescue`](https://www.gnu.org/software/ddrescue/), which retries and narrows down the bad areas.

When the disk size is not a multiple of `bs`, ddeck copies the full blocks first, then the end of the disk sector by sector, so that the zero padding never writes past the end of a destination of the same size.

## dd options by hardware

| Slowest disk | bs  | Direct read |
|--------------|-----|-------------|
| NVMe         | 16M | yes (if both disks are SSD/NVMe) |
| SATA SSD     | 8M  | yes (if both disks are SSD/NVMe) |
| HDD/USB/SD   | 4M  | no          |

Always set: `iflag=fullblock conv=noerror,sync status=progress`, plus `oflag=direct conv=fsync` when writing to a disk. For an image, `dd` reads the disk and ddeck writes the file (through `zstd` when compressed); for a restore, `dd` reads the file (through `zstd -dc` when compressed).

## Installation

Requires Go ≥ 1.22. From Windows, macOS or Linux:

```
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s -o ddeck .
```

The version shown next to the title is `dev` for such a build; add `-X ddeck/internal/version.Version=v1.1.0` to `-ldflags` to set it (release binaries have it).

This produces a static binary with no dependencies. The target machine only needs `lsblk` and GNU `dd`. On Ubuntu releases that ship the Rust rewrite of coreutils (uutils) as `dd`, ddeck uses `gnudd` (package `gnu-coreutils`) instead; without GNU `dd`, it refuses to copy, because uutils `dd` produced a wrong copy while reporting success. Optional: `zstd` (compressed images), `systemd-inhibit` (sleep blocking), `notify-send` (notifications), `screen` (`--screen`).

Ready-made binaries are on the [Releases](https://github.com/sylar6725/ddeck/releases) page.

```
sudo ./ddeck
sudo ./ddeck --screen    # inside a GNU screen session named "ddeck"
```

With `--screen`, ddeck runs in a `screen` session, so the copies go on when the terminal or the SSH connection closes. Detach with `Ctrl+A` then `D`; run `sudo ./ddeck --screen` again (or `sudo screen -r ddeck`) to come back to it. Quitting ddeck closes the session. `--version` prints the version.

## Keys

| Key     | Action |
|---------|--------|
| ↑/↓ j/k | move |
| Enter   | select |
| Esc     | previous step |
| Tab     | move focus to the Copies panel and back |
| v       | confirmation: verify after the copy · Copies panel: verify (or queue the verification of a running copy) |
| x       | cancel the selected copy or verification (Copies panel) |
| d       | remove a finished copy from the list |
| r       | rescan disks |
| p       | power the computer off once every copy is done (press again to cancel) |
| l / F2  | switch language English ⇄ French (`F2` also works while typing `YES`) |
| q       | quit (asks first if copies are running) |

In the image browser: Enter opens a partition (mounting it if needed), a folder or picks a file; `u` unmounts a partition ddeck mounted; ← or Backspace goes to the parent folder; `S` saves here and `N` creates a folder (backup); Esc goes back one step.

## Safe testing with loop devices

```
truncate -s 512M src.img dst.img
sudo losetup -fP --show src.img     # → /dev/loopX
sudo losetup -fP --show dst.img     # → /dev/loopY
printf 'label: gpt\n,,L\n' | sudo sfdisk /dev/loopX
sudo mkfs.ext4 /dev/loopXp1
sudo ./ddeck                        # loopX → loopY
cmp src.img dst.img && echo identical
```

## License

[MIT](LICENSE)

## Development

```
go vet ./... && go test ./...
```

End-to-end tests on real block devices (loop devices, a disk size that is not a multiple of `bs`, bad sectors simulated with `dmsetup`, partitioning an empty disk) need root:

```
go test -tags e2e -c -o dde2e.test ./internal/dd/ && sudo ./dde2e.test -test.v
go test -tags e2e -c -o diske2e.test ./internal/disk/ && sudo ./diske2e.test -test.v
```

GitHub Actions runs all of them on every push, and builds the release binary for every `v*` tag.

- [internal/disk/](internal/disk/): detection (`lsblk`) and content inspection
- [internal/dd/](internal/dd/): option selection and running `dd`
- [internal/ui/](internal/ui/): Bubble Tea interface
- [internal/i18n/](internal/i18n/): current language (English/French)
- [internal/power/](internal/power/): blocks sleep while copies run, powers off when done
