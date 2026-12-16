package poller

import (
	"math"
	"testing"
)

func TestComputeAdaptedCPELimitBytes(t *testing.T) {
	const GB = int64(1024 * 1024 * 1024)
	gb := func(v float64) int64 { return int64(math.Round(v * float64(GB))) }

	// Live scenario: CPE raw 218.94 GB + SIM usable remaining 196.62 GB = 415.56 GB -> floor 415 GB
	got := ComputeAdaptedCPELimitBytes(gb(218.94), gb(196.62))
	if got != 415*GB {
		t.Fatalf("got %d GB, want 415 GB", got/GB)
	}
	// Swapped SIM with 0 remaining -> triggers immediately at current CPE floor (218 GB)
	if got0 := ComputeAdaptedCPELimitBytes(gb(218.94), 0); got0 != 218*GB {
		t.Fatalf("got %d GB, want 218 GB", got0/GB)
	}
	// Fresh reset CPE (0 GB) + 0.5 GB remaining -> minimum 1 GB
	if gotMin := ComputeAdaptedCPELimitBytes(0, GB/2); gotMin != 1*GB {
		t.Fatalf("got %d GB, want 1 GB", gotMin/GB)
	}
}
