package development

import "testing"

func TestLocalStageKeepsMacFloor(t *testing.T) {
	// Prior measured Go check and receipt. Immediate free space can be
	// smaller than the floor because macOS counts reclaimable storage.
	var s Storage
	s.estimateLocal(4096, 74016858)
	s.LocalFreeBytes = s.StageAllocationBytes + s.ReturnEstimateBytes
	old := int64(20_000_000_000 + 74016858 + 69632)
	s.ImportantFreeBytes = &old
	if s.room() == nil {
		t.Fatal("accepted obsolete 68 KiB allowance despite larger retained evidence")
	}
	if s.ReturnEstimateBytes < 151552+4397 || s.StageAllocationBytes%4096 != 0 || s.StageAllocationBytes < s.StageBytes {
		t.Fatal(s)
	}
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
