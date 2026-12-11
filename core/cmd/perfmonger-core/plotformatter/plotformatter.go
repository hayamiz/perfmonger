package plotformatter

import (
	"bufio"
	"encoding/gob"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/ioutil"
	"os"
	"regexp"
	"sort"
	"strings"

	ss "github.com/hayamiz/perfmonger/core/internal/perfmonger"
)

type CmdOption struct {
	DiskFile        string
	CpuFile         string
	MemFile         string
	PerfmongerFile  string
	disk_only       string
	disk_only_regex *regexp.Regexp
}

// PlotFormatOption is a public option struct for direct invocation from Go code.
type PlotFormatOption struct {
	DiskFile       string
	CpuFile        string
	MemFile        string
	PerfmongerFile string
	DiskOnly       string
}

type DiskMetaEntry struct {
	Name string `json:"name"`
	Idx  int    `json:"idx"`
}

type DiskMeta struct {
	Devices []DiskMetaEntry `json:"devices"`
}

type CpuMeta struct {
	NumCore int `json:"num_core"`
}

type PlotMeta struct {
	Disk      DiskMeta `json:"disk"`
	Cpu       CpuMeta  `json:"cpu"`
	StartTime float64  `json:"start_time"`
	EndTime   float64  `json:"end_time"`
}

type DiskDatTmpFile struct {
	Name   string
	Path   string
	File   *os.File
	Writer *bufio.Writer
	Idx    int
}

type MemDatTmpFile struct {
	Name   string
	Path   string
	File   *os.File
	Writer *bufio.Writer
}

type CpuDatTmpFile struct {
	CoreId int
	Path   string
	File   *os.File
	Writer *bufio.Writer
}

func parseArgs(args []string) *CmdOption {
	var err error

	opt := new(CmdOption)
	fs := flag.NewFlagSet("plotformatter", flag.ExitOnError)

	fs.StringVar(&opt.DiskFile, "diskfile", "./disk.dat", "Disk usage data file for gnuplot")
	fs.StringVar(&opt.CpuFile, "cpufile", "./cpu.dat", "CPU usage data file for gnuplot")
	fs.StringVar(&opt.MemFile, "memfile", "./mem.dat", "Memory usage data file for gnuplot")
	fs.StringVar(&opt.PerfmongerFile, "perfmonger", "", "Perfmonger log file")
	fs.StringVar(&opt.disk_only, "disk-only",
		"", "Select disk devices by regex")

	fs.Parse(args)

	if opt.PerfmongerFile == "" {
		os.Stderr.WriteString("[ERROR] perfmonger log file is required.\n")
		os.Exit(1)
	}

	opt.disk_only_regex, err = regexp.Compile(opt.disk_only)
	if err != nil {
		panic(err)
	}

	return opt
}

func printCoreUsage(writer *bufio.Writer, elapsed_time float64, coreusage *ss.CpuCoreUsage) {
	writer.WriteString(
		fmt.Sprintf("%f\t%f\t%f\t%f\t%f\t%f\t%f\t%f\t%f\t%f\n",
			elapsed_time,
			coreusage.User,
			coreusage.Nice,
			coreusage.Sys,
			coreusage.Iowait,
			coreusage.Hardirq,
			coreusage.Softirq,
			coreusage.Steal,
			coreusage.Guest,
			coreusage.Idle))
}

func printMemUsage(writer *bufio.Writer, elapsed_time float64, mem *ss.MemStat) {
	if mem == nil {
		writer.WriteString("#")
		writer.WriteString(
			strings.Join([]string{
				"elapsed_time",     // 1
				"mem_total",        // 2
				"mem_used",         // 3
				"mem_free",         // 4
				"buffers",          // 5
				"cached",           // 6
				"swap_cached",      // 7
				"active",           // 8
				"inactive",         // 9
				"swap_total",       // 10
				"swap_free",        // 11
				"dirty",            // 12
				"writeback",        // 13
				"anon_pages",       // 14
				"mapped",           // 15
				"shmem",            // 16
				"slab",             // 17
				"s_reclaimable",    // 18
				"s_unreclaim",      // 19
				"kernel_stack",     // 20
				"page_tables",      // 21
				"nfs_unstable",     // 22
				"bounce",           // 23
				"commit_limit",     // 24
				"committed_as",     // 25
				"anon_huge_pages",  // 26
				"huge_pages_total", // 27
				"huge_pages_free",  // 28
				"huge_pages_rsvd",  // 29
				"huge_pages_surp",  // 30
				"hugepagesize"},    // 31
				"\t"))
		writer.WriteString("\n")
	} else {
		writer.WriteString(fmt.Sprintf("%f\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n",
			elapsed_time,
			mem.MemTotal,
			mem.MemTotal-mem.MemFree-mem.Buffers-mem.Cached-mem.SReclaimable,
			mem.MemFree,
			mem.Buffers,
			mem.Cached,
			mem.SwapCached,
			mem.Active,
			mem.Inactive,
			mem.SwapTotal,
			mem.SwapFree,
			mem.Dirty,
			mem.Writeback,
			mem.AnonPages,
			mem.Mapped,
			mem.Shmem,
			mem.Slab,
			mem.SReclaimable,
			mem.SUnreclaim,
			mem.KernelStack,
			mem.PageTables,
			mem.NFS_Unstable,
			mem.Bounce,
			mem.CommitLimit,
			mem.Committed_AS,
			mem.AnonHugePages,
			mem.HugePages_Total,
			mem.HugePages_Free,
			mem.HugePages_Rsvd,
			mem.HugePages_Surp,
			mem.Hugepagesize))
	}
}

// closeTmpFile closes a temp file handle. It is a package-level seam so tests
// can observe how many times each temp file is closed (a double-close is an
// FD-reuse hazard).
var closeTmpFile = func(f *os.File) error {
	return f.Close()
}

// createTmpFile creates a temp file. It is a package-level seam so tests can
// inject a creation failure for a specific kind of temp file.
var createTmpFile = func(dir, pattern string) (*os.File, error) {
	return ioutil.TempFile(dir, pattern)
}

// readTmpFile reads back a temp file. It is a package-level seam so tests can
// inject read failures.
var readTmpFile = func(path string) ([]byte, error) {
	return ioutil.ReadFile(path)
}

// flushWriter flushes a buffered writer. It is a package-level seam so tests
// can inject a Flush failure (e.g. a full disk / I/O error) and verify the
// error is propagated rather than silently dropped.
var flushWriter = func(w *bufio.Writer) error {
	return w.Flush()
}

// closeAndRemoveTmpFile closes a temp file exactly once (through the
// closeTmpFile seam) and then removes it from disk. It is deferred at creation
// time so every exit path, including panics, releases the handle and the file.
// The success path may already have removed the file; that error is ignored.
func closeAndRemoveTmpFile(f *os.File, path string) {
	closeTmpFile(f)
	os.Remove(path)
}

func makeDiskDatTmpFile(dname string, idx int) (*DiskDatTmpFile, error) {
	ret := new(DiskDatTmpFile)
	ret.Name = dname
	ret.Idx = idx

	f, err := createTmpFile("", "perfmonger-"+dname)
	if err != nil {
		return nil, fmt.Errorf("create temp file for disk %q: %w", dname, err)
	}
	ret.File = f
	ret.Path = f.Name()
	ret.Writer = bufio.NewWriter(f)

	return ret, nil
}

func makeMemDatTmpFile() (*MemDatTmpFile, error) {
	ret := new(MemDatTmpFile)

	f, err := ioutil.TempFile("", "perfmonger-mem")
	if err != nil {
		return nil, fmt.Errorf("create temp file for memory: %w", err)
	}
	ret.File = f
	ret.Path = f.Name()
	ret.Writer = bufio.NewWriter(f)

	return ret, nil
}

func makeCpuDatTmpFile(coreid int) (*CpuDatTmpFile, error) {
	ret := new(CpuDatTmpFile)
	ret.CoreId = coreid

	f, err := createTmpFile("", fmt.Sprintf("perfmonger-core%d-", coreid))
	if err != nil {
		return nil, fmt.Errorf("create temp file for cpu core %d: %w", coreid, err)
	}
	ret.File = f
	ret.Path = f.Name()
	ret.Writer = bufio.NewWriter(f)

	return ret, nil
}

// RunDirect executes the plot-formatter with the provided options directly,
// returning the PlotMeta result instead of writing it to stdout.
func RunDirect(option *PlotFormatOption) (*PlotMeta, error) {
	var diskOnlyRegex *regexp.Regexp
	if option.DiskOnly != "" {
		var err error
		diskOnlyRegex, err = regexp.Compile(option.DiskOnly)
		if err != nil {
			return nil, fmt.Errorf("invalid disk-only regex: %v", err)
		}
	}
	opt := &CmdOption{
		DiskFile:        option.DiskFile,
		CpuFile:         option.CpuFile,
		MemFile:         option.MemFile,
		PerfmongerFile:  option.PerfmongerFile,
		disk_only:       option.DiskOnly,
		disk_only_regex: diskOnlyRegex,
	}
	return runPlotFormat(opt)
}

func Run(args []string) {
	opt := parseArgs(args)
	meta, err := runPlotFormat(opt)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		os.Exit(1)
	}
	json_enc := json.NewEncoder(os.Stdout)
	json_enc.Encode(meta)
}

func runPlotFormat(opt *CmdOption) (*PlotMeta, error) {
	f, err := os.Open(opt.PerfmongerFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	input_reader, err := ss.NewPerfmongerLogReader(f)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", opt.PerfmongerFile, err)
	}
	defer input_reader.Close()
	dec := gob.NewDecoder(input_reader)

	var cheader ss.CommonHeader
	var pheader ss.PlatformHeader
	var records = make([]ss.StatRecord, 2)
	curr := 0

	err = dec.Decode(&cheader)
	if err == io.EOF {
		return nil, fmt.Errorf("empty log file")
	}
	if err != nil {
		return nil, err
	}
	err = dec.Decode(&pheader)
	if err == io.EOF {
		return nil, fmt.Errorf("incomplete log file: missing platform header")
	}
	if err != nil {
		return nil, err
	}

	// read first record
	err = dec.Decode(&records[curr])
	if err == io.EOF {
		return nil, fmt.Errorf("incomplete log file: no records")
	} else if err != nil {
		return nil, err
	}
	if records[curr].Cpu == nil {
		return nil, fmt.Errorf("malformed log file: first record has no CPU data")
	}
	t0 := records[curr].Time
	curr ^= 1

	meta_set := false
	meta := PlotMeta{}
	meta.StartTime = float64(records[0].Time.UnixNano()) / 1.0e9

	disk_dat_files := map[string]*DiskDatTmpFile{}
	cpu_dat_files := make([]*CpuDatTmpFile, records[0].Cpu.NumCore)
	meta.Cpu.NumCore = records[0].Cpu.NumCore

	f, err = os.Create(opt.CpuFile)
	if err != nil {
		return nil, fmt.Errorf("create cpu data file: %w", err)
	}
	defer f.Close()
	cpu_writer := bufio.NewWriter(f)

	cpu_writer.WriteString("# All cpu usage\n")
	cpu_writer.WriteString("# elapsed_time\t%usr\t%nice\t%sys\t%iowait\t%hardirq\t%softirq\t%steal\t%guest\t%idle\n")

	f, err = os.Create(opt.MemFile)
	if err != nil {
		return nil, fmt.Errorf("create mem data file: %w", err)
	}
	defer f.Close()
	mem_writer := bufio.NewWriter(f)

	for {
		prev_rec := &records[curr^1]
		cur_rec := &records[curr]

		err := dec.Decode(cur_rec)
		if err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("decode record: %w", err)
		}

		// Disk usage
		dusage, err := ss.GetDiskUsage1(prev_rec.Time, prev_rec.Disk,
			cur_rec.Time, cur_rec.Disk,
			opt.disk_only_regex)
		if err != nil {
			return nil, fmt.Errorf("compute disk usage: %w", err)
		}
		didx := 0

		var dnames []string
		for dname, _ := range *dusage {
			if dname != "total" {
				dnames = append(dnames, dname)
			}
		}
		sort.Strings(dnames)
		dnames = append(dnames, "total")

		// for dname, dusage_entry := range *dusage {
		for _, dname := range dnames {
			dusage_entry, ok := (*dusage)[dname]
			if !ok {
				return nil, fmt.Errorf("device %q not found in disk usage", dname)
			}

			if !meta_set {
				meta.Disk.Devices =
					append(meta.Disk.Devices,
						DiskMetaEntry{Name: dname, Idx: didx})
			}

			disk_dat, ok := disk_dat_files[dname]
			if !ok {
				disk_dat, err = makeDiskDatTmpFile(dname, didx)
				if err != nil {
					return nil, err
				}
				disk_dat_files[dname] = disk_dat
				defer closeAndRemoveTmpFile(disk_dat.File, disk_dat.Path)

				disk_dat.Writer.WriteString("\n\n\n")
				disk_dat.Writer.WriteString("# device: " + disk_dat.Name + "\n")
				disk_dat.Writer.WriteString(fmt.Sprintln(
					"# elapsed_time\tr_iops\tw_iops\tr_MB/s\tw_MB/s\tr_latency\tw_latency\tr_avgsz\tw_avgsz\tqdepth"))
			}

			elapsed_time := prev_rec.Time.Sub(t0).Seconds()
			disk_dat.Writer.WriteString(
				fmt.Sprintf("%f\t%f\t%f\t%f\t%f\t%f\t%f\t%f\t%f\t%f\n",
					elapsed_time,
					dusage_entry.RdIops,
					dusage_entry.WrIops,
					dusage_entry.RdSecps*512.0/1024.0/1024.0,
					dusage_entry.WrSecps*512.0/1024.0/1024.0,
					dusage_entry.RdLatency,
					dusage_entry.WrLatency,
					dusage_entry.AvgRdSize,
					dusage_entry.AvgWrSize,
					dusage_entry.ReqQlen))

			didx += 1
		}

		// Cpu usage
		cusage, err := ss.GetCpuUsage(prev_rec.Cpu, cur_rec.Cpu)
		if err != nil {
			return nil, fmt.Errorf("compute cpu usage: %w", err)
		}
		for coreid, coreusage := range cusage.CoreUsages {
			cpu_dat := cpu_dat_files[coreid]
			if cpu_dat == nil {
				cpu_dat, err = makeCpuDatTmpFile(coreid)
				if err != nil {
					return nil, err
				}
				cpu_dat_files[coreid] = cpu_dat
				defer closeAndRemoveTmpFile(cpu_dat.File, cpu_dat.Path)

				cpu_dat.Writer.WriteString(fmt.Sprintf("\n\n\n# core: %d\n", coreid))
				cpu_dat.Writer.WriteString("# elapsed_time\t%usr\t%nice\t%sys\t%iowait\t%hardirq\t%softirq\t%steal\t%guest\t%idle\n")
			}

			printCoreUsage(cpu_dat.Writer, prev_rec.Time.Sub(t0).Seconds(), coreusage)
		}
		printCoreUsage(cpu_writer, prev_rec.Time.Sub(t0).Seconds(), cusage.All)

		if !meta_set {
			// print column labels
			printMemUsage(mem_writer, prev_rec.Time.Sub(t0).Seconds(), nil)
		}
		printMemUsage(mem_writer, prev_rec.Time.Sub(t0).Seconds(), cur_rec.Mem)

		curr ^= 1
		meta_set = true
	}

	meta.EndTime = float64(records[curr^1].Time.UnixNano()) / 1.0e9

	for _, disk_dat := range disk_dat_files {
		// Flush buffered data to the temp file. The handle itself is closed
		// exactly once by the deferred close registered at creation time, so
		// it is intentionally not closed here (avoids an FD-reuse hazard).
		if err := flushWriter(disk_dat.Writer); err != nil {
			return nil, fmt.Errorf("failed to flush disk data for device %q: %v", disk_dat.Name, err)
		}
	}

	f, err = os.Create(opt.DiskFile)
	if err != nil {
		return nil, fmt.Errorf("create disk data file: %w", err)
	}
	defer f.Close()
	df_writer := bufio.NewWriter(f)

	for _, dev := range meta.Disk.Devices {
		disk_dat, ok := disk_dat_files[dev.Name]
		if !ok {
			return nil, fmt.Errorf("internal error: no data file for device %q", dev.Name)
		}

		content, err := readTmpFile(disk_dat.Path)
		if err != nil {
			return nil, fmt.Errorf("read disk temp file for device %q: %w", dev.Name, err)
		}

		df_writer.Write(content)

		os.Remove(disk_dat.Path)
	}
	if err := flushWriter(df_writer); err != nil {
		return nil, fmt.Errorf("failed to flush disk data file %q: %v", opt.DiskFile, err)
	}

	for _, cpu_dat := range cpu_dat_files {
		// Flush buffered data; the handle is closed exactly once by the
		// deferred close registered at creation time (avoids double-close).
		if err := flushWriter(cpu_dat.Writer); err != nil {
			return nil, fmt.Errorf("failed to flush cpu data for core %d: %v", cpu_dat.CoreId, err)
		}

		content, err := readTmpFile(cpu_dat.Path)
		if err != nil {
			return nil, fmt.Errorf("read cpu temp file for core %d: %w", cpu_dat.CoreId, err)
		}

		cpu_writer.Write(content)
		os.Remove(cpu_dat.Path)
	}
	if err := flushWriter(cpu_writer); err != nil {
		return nil, fmt.Errorf("failed to flush cpu data file %q: %v", opt.CpuFile, err)
	}
	if err := flushWriter(mem_writer); err != nil {
		return nil, fmt.Errorf("failed to flush mem data file %q: %v", opt.MemFile, err)
	}

	return &meta, nil
}