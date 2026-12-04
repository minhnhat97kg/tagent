package web

import (
	"math"
	"testing"
)

func TestParseSystemOutputs(t *testing.T) {
	mem, cores, err := parseSysctl("17179869184\n8\n")
	if err != nil || mem != 17179869184 || cores != 8 {
		t.Fatal(mem, cores, err)
	}
	vm := "Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free: 100.\nPages active: 5.\nPages inactive: 50.\nPages speculative: 50.\nPages wired down: 9.\n"
	used, err := parseMemUsed(vm, 16384*1000) // 200 available pages of 1000
	if err != nil || used != 16384*800 {
		t.Fatal(used, err)
	}
	cpu, err := parseCPU("CPU usage: 1% user, 2% sys, 97% idle\nCPU usage: 17.91% user, 16.70% sys, 65.37% idle \n")
	if err != nil || math.Abs(cpu-34.61) > 0.001 {
		t.Fatal(cpu, err)
	}
	if parseThermal("Note: No thermal warning level has been recorded\n") != "nominal" || parseThermal(" CPU_Speed_Limit = 80\n") != "throttled" {
		t.Fatal("thermal")
	}
}

func TestParseMacmonTemps(t *testing.T) {
	cpu, gpu := parseMacmonTemps(`{"temp":{"cpu_temp_avg":70.184067,"gpu_temp_avg":63.166531}}`)
	if cpu == nil || gpu == nil || *cpu != 70.2 || *gpu != 63.2 {
		t.Fatal(cpu, gpu)
	}
	if cpu, gpu := parseMacmonTemps(`{"temp":{}}`); cpu != nil || gpu != nil {
		t.Fatal("missing temps must be nil")
	}
	if cpu, _ := parseMacmonTemps("not json"); cpu != nil {
		t.Fatal("bad json must be nil")
	}
}
