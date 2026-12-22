package development

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// Storage records estimates, not limits. Existing retained runs already count
// against available space. Another process can still consume it after preflight.
type Storage struct {
	LocalFreeBytes, StageBytes, ReturnEstimateBytes int64
	StageAllocationBytes                            int64  `json:",omitempty"`
	ImportantFreeBytes                              *int64 `json:",omitempty"`
	ScratchMiB                                      int64  `json:",omitempty"`
}

// 6d48036, Go 1.27.3 Linux/amd64, 2026-12-22 (roadmap 1.2.3): retain
// all three phases' work directories for sizing only. Subtract the initial
// input tree and the known tar streams so different inputs are counted below.
const buildBytes = (618424-72376)*1024 - 256933888 - 3185664 - 2*256000

// run-1659737431, e0c4fbf: full allocated receipt including transport log,
// plus space for the overlapping fetch archive estimated from its unpacked
// tar. Output depends on the check; this is a measured baseline, not a bound.
func (s *Storage) estimateLocal(block int64, sizes ...int64) {
	rounded := func(n int64) int64 { return ((n + block - 1) / block) * block }
	s.StageBytes = 0
	s.StageAllocationBytes = 0
	if len(sizes) != 0 {
		s.StageAllocationBytes = 2 * block // inputs.sha256 and the resumable worker request
	}
	for _, size := range sizes {
		s.StageBytes += size
		s.StageAllocationBytes += rounded(size)
	}
	s.ReturnEstimateBytes = rounded(151552) + rounded(51200)
}

type byteCount int64

func (n *byteCount) Write(p []byte) (int, error) {
	*n += byteCount(len(p))
	return len(p), nil
}

// Count the actual Git tar format, including headers and padding, without
// writing an archive or retaining it in memory during the space check.
func (s *Storage) preflight(root, revision, dir string, inputs map[string]string) error {
	var source byteCount
	cmd := exec.Command("git", "archive", "--format=tar", revision)
	cmd.Dir, cmd.Stdout = root, &source
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("size pinned source: %w", err)
	}
	sizes := []int64{int64(source)}
	for _, path := range inputs {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("not a regular check input: %s", path)
		}
		sizes = append(sizes, info.Size())
	}
	return s.measure(dir, sizes...)
}

// A reconnect has no new source or SDK to stage. Measure only its return.
func (s *Storage) measure(dir string, sizes ...int64) error {
	var disk syscall.Statfs_t
	if err := syscall.Statfs(dir, &disk); err != nil {
		return err
	}
	s.estimateLocal(int64(disk.Bsize), sizes...)
	s.LocalFreeBytes = int64(disk.Bavail) * int64(disk.Bsize)
	var err error
	s.ImportantFreeBytes, err = importantSpace(dir)
	return err
}

// Pool D418/D1067: keep 20 decimal GB available on the Mac. Staging a
// Linux check is not an iCloud move. Physical room is a separate condition.
func (s Storage) room() error {
	const macFloor = 20_000_000_000
	need := s.StageAllocationBytes + s.ReturnEstimateBytes
	if s.LocalFreeBytes < need {
		return fmt.Errorf("insufficient local check storage: %d bytes free, %d estimated", s.LocalFreeBytes, need)
	}
	if n := s.ImportantFreeBytes; n != nil && *n-macFloor < need {
		return fmt.Errorf("check staging would breach the Mac storage floor: %d bytes available, %d estimated, %d required to remain", *n, need, macFloor)
	}
	return nil
}

func expandedBytes(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	return io.Copy(io.Discard, gz)
}

// offload requests transfer plus unpacked input by default. Its --disk is
// the total, not a supplement. The source also becomes a worktree and a Git
// object store. The shared scheduler chooses a host with this much scratch.
func (s *Storage) request(stage string, inputs map[string]string) error {
	source, err := os.Stat(filepath.Join(stage, "source.tar"))
	if err != nil {
		return err
	}
	scratch := buildBytes + 2*source.Size()
	s.StageBytes = source.Size()
	for name := range inputs {
		path := filepath.Join(stage, name)
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		s.StageBytes += info.Size()
		n, err := expandedBytes(path)
		if err != nil {
			return fmt.Errorf("size %s: %w", name, err)
		}
		scratch += n
	}
	const mib = 1024 * 1024
	s.ScratchMiB = (2*s.StageBytes + scratch + mib - 1) / mib
	return nil
}
