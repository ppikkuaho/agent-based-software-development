package development

import "testing"

func TestLocalStageKeepsMacFloor(t *testing.T) {
	// Prior measured Go check and receipt. Immediate free space can be
	// smaller than the floor because macOS counts reclaimable storage.
	s := Storage{StageBytes: 74016858, ReturnEstimateBytes: 69632}
	s.LocalFreeBytes = s.StageBytes + s.ReturnEstimateBytes
	available := int64(20_000_000_000) + s.LocalFreeBytes
	s.ImportantFreeBytes = &available
	if err := s.room(); err != nil {
		t.Fatal(err)
	}
	available--
	if s.room() == nil {
		t.Fatal("allowed staging across the Mac floor")
	}
	available++
	s.LocalFreeBytes--
	if s.room() == nil {
		t.Fatal("reclaimable storage replaced physical room")
	}
	s.LocalFreeBytes++
	s.ImportantFreeBytes = nil
	if err := s.room(); err != nil {
		t.Fatal("applied Mac floor elsewhere", err)
	}
}
