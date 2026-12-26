package htop

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const procCPUInfoFile = "/proc/cpuinfo"

// CPUMeter is the usage of one CPU between the last two samples, split like
// htop's CPU bar. The shares are percentages of the elapsed time; what is left
// is idle and iowait.
type CPUMeter struct {
	Online  bool // false if the CPU was offline in either sample
	Nice    float64
	User    float64
	System  float64 // system + irq + softirq
	Virtual float64 // steal + guest
	FreqMHz int     // 0 if unknown
}

// Percent returns the total non-idle share.
func (m CPUMeter) Percent() float64 {
	return min(m.Nice+m.User+m.System+m.Virtual, 100)
}

// GetMeters returns the usage of every CPU, indexed by CPU number, for the
// interval between the last two UpdateUsage calls, with current frequencies.
func GetMeters() []CPUMeter {
	freqs := readFrequencies(len(currentUsage))
	meters := make([]CPUMeter, len(currentUsage))
	for cpu := range meters {
		meters[cpu] = newCPUMeter(prevUsage[cpu], currentUsage[cpu])
		meters[cpu].FreqMHz = freqs[cpu]
	}
	return meters
}

func newCPUMeter(prev, cur cpuUsageStruct) CPUMeter {
	if prev.calcTotal == 0 || cur.calcTotal == 0 {
		return CPUMeter{}
	}
	total := float64(max(saturatingSub(cur.calcTotal, prev.calcTotal), 1))
	share := func(cur, prev uint64) float64 {
		return float64(saturatingSub(cur, prev)) / total * 100
	}
	return CPUMeter{
		Online: true,
		// user and nice include guest time, which is shown as Virtual.
		Nice:    share(saturatingSub(cur.nice, cur.guestNice), saturatingSub(prev.nice, prev.guestNice)),
		User:    share(saturatingSub(cur.user, cur.guest), saturatingSub(prev.user, prev.guest)),
		System:  share(cur.calcSystem, prev.calcSystem),
		Virtual: share(cur.steal+cur.calcGuest, prev.steal+prev.calcGuest),
	}
}

// saturatingSub returns a-b, or 0 if b is larger. Kernel counters are rounded
// and can step back slightly.
func saturatingSub(a, b uint64) uint64 {
	if b > a {
		return 0
	}
	return a - b
}

// readFrequencies returns the current frequency in MHz of each CPU, 0 where it
// is unknown. Like htop it prefers cpufreq and falls back to /proc/cpuinfo.
func readFrequencies(numCPUs int) []int {
	freqs := make([]int, numCPUs)
	found := false
	for cpu := range freqs {
		path := filepath.Join(sysfsRoot, "cpu", fmt.Sprintf("cpu%d", cpu), "cpufreq", "scaling_cur_freq")
		if khz, err := readInt(path); err == nil {
			freqs[cpu] = khz / 1000
			found = true
		}
	}
	if found {
		return freqs
	}
	if data, err := os.ReadFile(procCPUInfoFile); err == nil {
		parseCPUInfo(string(data), freqs)
	}
	return freqs
}

// parseCPUInfo fills freqs from the "cpu MHz" lines of /proc/cpuinfo.
func parseCPUInfo(info string, freqs []int) {
	cpu := -1
	for line := range strings.Lines(info) {
		key, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "processor":
			n, err := strconv.Atoi(value)
			if err != nil {
				n = -1
			}
			cpu = n
		case "cpu MHz":
			mhz, err := strconv.ParseFloat(value, 64)
			if err == nil && cpu >= 0 && cpu < len(freqs) {
				freqs[cpu] = int(mhz)
			}
		}
	}
}
