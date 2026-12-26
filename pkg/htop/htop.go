// Package htop provides the htop API and services.
package htop

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	sysfsRoot    = "/sys/devices/system"
	procStatFile = "/proc/stat"
)

// NoCPU marks an unused entry in coreStruct.CPUs.
const NoCPU = -1

// coreStruct is a physical core. With SMT off only CPUs[0] is used and
// CPUs[1] is NoCPU.
type coreStruct struct {
	ID   int
	CPUs [2]int
}

// ccdStruct is a set of cores sharing an L3 cache; ID is the L3 cache id.
type ccdStruct struct {
	ID    int
	Cores []coreStruct
}

// nodeStruct is a NUMA node.
type nodeStruct struct {
	ID   int
	CCDs []ccdStruct
}

type TopologyStruct struct {
	Nodes []nodeStruct
	SMTon bool
}

var topology TopologyStruct

// cpuUsageStruct holds one CPU's cumulative time counters from /proc/stat, in
// clock ticks since boot, grouped the way htop groups them. Usage over an
// interval is the change in a counter divided by the change in calcTotal. All
// fields are zero for an offline CPU.
type cpuUsageStruct struct {
	// Raw /proc/stat columns, in file order.
	user      uint64 // includes guest  use user - guest
	nice      uint64 // includes guestNice  use  nice - guestNice
	system    uint64
	idle      uint64
	iowait    uint64
	irq       uint64
	softirq   uint64
	steal     uint64
	guest     uint64
	guestNice uint64

	// Values calculated from the raw columns.
	calcGuest  uint64 // guest + guestNice
	calcSystem uint64 // system + irq + softirq
	calcIdle   uint64 // idle + iowait
	calcTotal  uint64 // user + nice + calcSystem + calcIdle + steal
}

// prevUsage and currentUsage are the last two samples, indexed by CPU number.
// prevUsage is all zero until the second sample.
var (
	prevUsage    []cpuUsageStruct
	currentUsage []cpuUsageStruct
)

// Init prepares the htop services and reports whether it succeeded.
func Init() bool {
	if err := buildTopology(); err != nil {
		fmt.Fprintln(os.Stderr, "htop: build topology:", err)
		return false
	}
	currentUsage = make([]cpuUsageStruct, topology.maxCPU()+1)
	if err := UpdateUsage(); err != nil {
		fmt.Fprintln(os.Stderr, "htop: read cpu usage:", err)
		return false
	}
	return true
}

func GetTopology() TopologyStruct {
	return topology
}

// DumpTopology prints the topology to stdout for debugging.
func DumpTopology() {
	fmt.Printf("topology: nodes=%d smt=%t\n", len(topology.Nodes), topology.SMTon)
	for _, node := range topology.Nodes {
		fmt.Printf("node %d: ccds=%d\n", node.ID, len(node.CCDs))
		for _, ccd := range node.CCDs {
			fmt.Printf("  ccd %d: cores=%d\n", ccd.ID, len(ccd.Cores))
			for _, core := range ccd.Cores {
				fmt.Printf("    core %d: cpus=%d", core.ID, core.CPUs[0])
				if core.CPUs[1] != NoCPU {
					fmt.Printf(",%d", core.CPUs[1])
				}
				fmt.Println()
			}
		}
	}
}

func GetUsage() []cpuUsageStruct {
	return currentUsage
}

// buildTopology populates topology from sysfs.
func buildTopology() error {
	t, err := readTopology(sysfsRoot)
	if err != nil {
		return err
	}
	topology = t
	return nil
}

// readTopology reads the online CPUs of every NUMA node under root. Nodes, the
// CCDs in a node, and the cores in a CCD are each sorted by ascending id.
// Nodes without CPUs (memory only) are left out.
func readTopology(root string) (TopologyStruct, error) {
	var t TopologyStruct

	nodeDirs, err := filepath.Glob(filepath.Join(root, "node", "node[0-9]*"))
	if err != nil {
		return t, err
	}
	for _, dir := range nodeDirs {
		id, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(dir), "node"))
		if err != nil {
			return t, err
		}
		cpus, err := readCPUList(filepath.Join(dir, "cpulist"))
		if err != nil {
			return t, err
		}
		if len(cpus) == 0 {
			continue
		}
		node := nodeStruct{ID: id}
		for _, cpu := range cpus {
			if err := node.addCPU(root, cpu); err != nil {
				return t, err
			}
		}
		slices.SortFunc(node.CCDs, func(a, b ccdStruct) int { return cmp.Compare(a.ID, b.ID) })
		for _, ccd := range node.CCDs {
			slices.SortFunc(ccd.Cores, func(a, b coreStruct) int { return cmp.Compare(a.ID, b.ID) })
			for _, core := range ccd.Cores {
				if core.CPUs[1] != NoCPU {
					t.SMTon = true
				}
			}
		}
		t.Nodes = append(t.Nodes, node)
	}
	if len(t.Nodes) == 0 {
		return t, fmt.Errorf("no NUMA nodes with CPUs under %s", root)
	}
	slices.SortFunc(t.Nodes, func(a, b nodeStruct) int { return cmp.Compare(a.ID, b.ID) })
	return t, nil
}

// addCPU files cpu under its CCD and core, creating them if needed.
func (n *nodeStruct) addCPU(root string, cpu int) error {
	cpuDir := filepath.Join(root, "cpu", fmt.Sprintf("cpu%d", cpu))
	coreID, err := readInt(filepath.Join(cpuDir, "topology", "core_id"))
	if err != nil {
		return err
	}
	ccdID, err := readL3ID(cpuDir)
	if err != nil {
		return err
	}

	i := slices.IndexFunc(n.CCDs, func(c ccdStruct) bool { return c.ID == ccdID })
	if i < 0 {
		i = len(n.CCDs)
		n.CCDs = append(n.CCDs, ccdStruct{ID: ccdID})
	}
	ccd := &n.CCDs[i]

	j := slices.IndexFunc(ccd.Cores, func(c coreStruct) bool { return c.ID == coreID })
	if j < 0 {
		ccd.Cores = append(ccd.Cores, coreStruct{ID: coreID, CPUs: [2]int{cpu, NoCPU}})
		return nil
	}
	core := &ccd.Cores[j]
	if core.CPUs[1] != NoCPU {
		return fmt.Errorf("cpu%d: core %d in ccd %d already has two cpus", cpu, coreID, ccdID)
	}
	core.CPUs[1] = cpu
	return nil
}

// readL3ID returns the id of the L3 cache used by the CPU at cpuDir.
func readL3ID(cpuDir string) (int, error) {
	indexes, err := filepath.Glob(filepath.Join(cpuDir, "cache", "index[0-9]*"))
	if err != nil {
		return 0, err
	}
	for _, index := range indexes {
		level, err := readInt(filepath.Join(index, "level"))
		if err != nil {
			return 0, err
		}
		if level == 3 {
			return readInt(filepath.Join(index, "id"))
		}
	}
	return 0, fmt.Errorf("no L3 cache found in %s", cpuDir)
}

func readInt(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", path, err)
	}
	return n, nil
}

// readCPUList parses a sysfs CPU list such as "0-7,16-23" in ascending order.
func readCPUList(path string) ([]int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	list := strings.TrimSpace(string(data))
	if list == "" {
		return nil, nil
	}
	var cpus []int
	for part := range strings.SplitSeq(list, ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		if !isRange {
			hi = lo
		}
		first, err := strconv.Atoi(lo)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		last, err := strconv.Atoi(hi)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for cpu := first; cpu <= last; cpu++ {
			cpus = append(cpus, cpu)
		}
	}
	return cpus, nil
}

// maxCPU returns the highest CPU number in the topology.
func (t TopologyStruct) maxCPU() int {
	highest := NoCPU
	for _, node := range t.Nodes {
		for _, ccd := range node.CCDs {
			for _, core := range ccd.Cores {
				highest = max(highest, core.CPUs[0], core.CPUs[1])
			}
		}
	}
	return highest
}

// UpdateUsage takes a new usage sample: currentUsage moves to prevUsage and is
// replaced by fresh counters. On error both samples are left unchanged.
func UpdateUsage() error {
	data, err := os.ReadFile(procStatFile)
	if err != nil {
		return err
	}
	next, err := parseUsage(string(data), len(currentUsage))
	if err != nil {
		return err
	}
	prevUsage, currentUsage = currentUsage, next
	return nil
}

// parseUsage extracts the per-CPU counters from the contents of /proc/stat.
// CPUs numbered numCPUs or higher are ignored.
func parseUsage(stat string, numCPUs int) ([]cpuUsageStruct, error) {
	usage := make([]cpuUsageStruct, numCPUs)
	for line := range strings.Lines(stat) {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.HasPrefix(fields[0], "cpu") {
			break // the cpu lines come first
		}
		if fields[0] == "cpu" {
			continue // sum of all CPUs
		}
		cpu, err := strconv.Atoi(strings.TrimPrefix(fields[0], "cpu"))
		if err != nil {
			return nil, fmt.Errorf("bad cpu name %q", fields[0])
		}
		if cpu >= numCPUs {
			continue
		}

		var u cpuUsageStruct
		columns := [...]*uint64{
			&u.user, &u.nice, &u.system, &u.idle, &u.iowait,
			&u.irq, &u.softirq, &u.steal, &u.guest, &u.guestNice,
		}
		// Older kernels omit trailing columns, which then stay zero.
		for i, field := range fields[1:min(len(fields), len(columns)+1)] {
			if *columns[i], err = strconv.ParseUint(field, 10, 64); err != nil {
				return nil, fmt.Errorf("%s: %w", fields[0], err)
			}
		}

		u.calcGuest = u.guest + u.guestNice
		u.calcSystem = u.system + u.irq + u.softirq
		u.calcIdle = u.idle + u.iowait
		// The kernel already counts guest time in user and nice, so adding
		// calcGuest here would count it twice.
		u.calcTotal = u.user + u.nice + u.calcSystem + u.calcIdle + u.steal
		usage[cpu] = u
	}
	return usage, nil
}
