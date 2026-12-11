package summarizer

import (
	"encoding/gob"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"

	projson "github.com/hayamiz/go-projson"
	ss "github.com/hayamiz/perfmonger/core/internal/perfmonger"
)

// SummaryOption represents all options for the summarizer component
// This struct is now public for direct use by cobra commands
type SummaryOption struct {
	Logfile       string
	Title         string
	JSON          bool
	DiskOnly      string
	DiskOnlyRegex *regexp.Regexp
}

func parseArgs(args []string, option *SummaryOption) {
	var err error

	fs := flag.NewFlagSet("summarizer", flag.ExitOnError)

	fs.BoolVar(&option.JSON, "json",
		false, "Show summary in JSON")
	fs.StringVar(&option.Title, "title",
		"", "Title of summary")
	fs.StringVar(&option.DiskOnly, "disk-only",
		"", "Select disk devices by regex")

	fs.Parse(args)

	if len(fs.Args()) < 1 {
		fmt.Fprintln(os.Stderr, "Insufficient argument")
		os.Exit(1)
	}

	option.DiskOnlyRegex, err = regexp.Compile(option.DiskOnly)
	if err != nil {
		panic(err)
	}

	option.Logfile = fs.Args()[0]
}

// NewSummaryOption creates a SummaryOption with default values
func NewSummaryOption() *SummaryOption {
	return &SummaryOption{
		Logfile:       "",
		Title:         "",
		JSON:          false,
		DiskOnly:      "",
		DiskOnlyRegex: nil,
	}
}

// RunWithOption executes the summarizer with the provided options.
// It is a thin backward-compatible wrapper around RunDirect that writes
// to os.Stdout.
func RunWithOption(option *SummaryOption) {
	if err := RunDirect(option, os.Stdout); err != nil {
		panic(err)
	}
}

func Run(args []string) {
	option := NewSummaryOption()
	parseArgs(args, option)
	if err := RunDirect(option, os.Stdout); err != nil {
		panic(err)
	}
}

// RunDirect executes the summarizer with the provided SummaryOption directly.
// Output is written to the provided io.Writer. This avoids the double
// conversion: SummaryOption -> args -> parseArgs -> SummaryOption.
func RunDirect(option *SummaryOption, out io.Writer) error {
	var cheader ss.CommonHeader
	var pheader ss.PlatformHeader

	// Compile disk-only regex here for callers (e.g., cobra) that set
	// DiskOnly as a string without populating DiskOnlyRegex.
	if option.DiskOnlyRegex == nil {
		re, err := regexp.Compile(option.DiskOnly)
		if err != nil {
			return err
		}
		option.DiskOnlyRegex = re
	}

	f, err := os.Open(option.Logfile)
	if err != nil {
		return err
	}
	defer f.Close()

	input_reader, err := ss.NewPerfmongerLogReader(f)
	if err != nil {
		return fmt.Errorf("read %s: %w", option.Logfile, err)
	}
	defer input_reader.Close()
	dec := gob.NewDecoder(input_reader)

	err = dec.Decode(&cheader)
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return err
	}
	err = dec.Decode(&pheader)
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return err
	}

	var fst_record ss.StatRecord
	// read first record
	err = dec.Decode(&fst_record)
	if err == io.EOF {
		return nil
	} else if err != nil {
		return err
	}

	// Per-core frequencies are instantaneous samples rather than cumulative
	// counters, so they are averaged over every record instead of being
	// derived from the first and last records.
	freq_summary := ss.NewCpuFreqSummary()
	freq_summary.Add(fst_record.CpuFreq)

	// loop until last line.
	//
	// lst_records is a two-element ping-pong buffer; each successful decode
	// lands in lst_records[idx] and then idx flips, so the slot opposite to
	// idx holds the most recently decoded record. The buffer is left
	// un-seeded: gob.Decode reuses (rather than fully overwrites) maps and
	// slices in the destination, so pre-populating a slot would let stale
	// fields from an earlier record leak into a later one. To still handle a
	// single-record log, track whether the loop decoded anything and fall
	// back to fst_record when it did not.
	var lst_records [2]ss.StatRecord
	idx := 0
	decoded := false
	for {
		err = dec.Decode(&lst_records[idx])
		if err == io.EOF {
			break
		} else if err != nil {
			return err
		}

		decoded = true
		freq_summary.Add(lst_records[idx].CpuFreq)
		idx ^= 1
	}

	// For a multi-record log the last decoded record lives in the slot
	// opposite to idx. For a one-record log nothing was decoded here, so the
	// last record is the first record itself.
	lst_record := fst_record
	if decoded {
		lst_record = lst_records[idx^1]
	}

	var cpu_usage *ss.CpuUsage = nil
	var intr_usage *ss.InterruptUsage = nil
	var disk_usage *ss.DiskUsage = nil
	var net_usage *ss.NetUsage = nil

	if fst_record.Cpu != nil && lst_record.Cpu != nil {
		cpu_usage, err = ss.GetCpuUsage(fst_record.Cpu, lst_record.Cpu)
	}

	if fst_record.Interrupt != nil && lst_record.Interrupt != nil {
		intr_usage, err = ss.GetInterruptUsage(
			fst_record.Time, fst_record.Interrupt,
			lst_record.Time, lst_record.Interrupt,
		)
	}

	if fst_record.Disk != nil && lst_record.Disk != nil {
		disk_usage, err = ss.GetDiskUsage1(
			fst_record.Time, fst_record.Disk,
			lst_record.Time, lst_record.Disk,
			option.DiskOnlyRegex)
	}

	if fst_record.Net != nil && lst_record.Net != nil {
		net_usage, err = ss.GetNetUsage(
			fst_record.Time, fst_record.Net,
			lst_record.Time, lst_record.Net)
	}
	_ = err // preserve existing behavior: accumulated errors above are ignored

	interval := lst_record.Time.Sub(fst_record.Time)

	if option.JSON {
		printer := projson.NewPrinter()

		printer.BeginObject()
		printer.PutKey("exectime")
		printer.PutFloatFmt(interval.Seconds(), "%.3f")
		if metaKeys := cheader.SortedMetaKeys(); len(metaKeys) > 0 {
			printer.PutKey("meta")
			printer.BeginObject()
			for _, k := range metaKeys {
				printer.PutKey(k)
				printer.PutString(cheader.Meta[k])
			}
			printer.FinishObject()
		}
		if cpu_usage != nil {
			printer.PutKey("cpu")
			cpu_usage.WriteJsonTo(printer)
		}

		if freq_summary.HasData() {
			printer.PutKey("cpufreq")
			freq_summary.WriteJsonTo(printer)
		}

		if intr_usage != nil {
			printer.PutKey("intr")
			intr_usage.WriteJsonTo(printer)
		}

		if disk_usage != nil {
			printer.PutKey("disk")
			disk_usage.WriteJsonTo(printer)
		}

		if net_usage != nil {
			printer.PutKey("net")
			net_usage.WriteJsonTo(printer)
		}

		printer.FinishObject()

		if err := writeJSON(printer, out); err != nil {
			return err
		}
	} else {
		if option.Title == "" {
			fmt.Fprintln(out, "== performance summary ==")
		} else {
			fmt.Fprintf(out, "== performance summary of '%s' ==\n", option.Title)
		}
		fmt.Fprintf(out, `
Duration: %.3f sec

`,
			interval.Seconds())
		if metaKeys := cheader.SortedMetaKeys(); len(metaKeys) > 0 {
			fmt.Fprintln(out, "Metadata:")
			for _, k := range metaKeys {
				fmt.Fprintf(out, "  %s: %s\n", k, cheader.Meta[k])
			}
			fmt.Fprintln(out, "")
		}
		if cpu_usage != nil {
			fmt.Fprintf(out, `* Average CPU usage (MAX: %d %%)
  * Non-idle usage: %.2f %%
       %%usr: %.2f %%
       %%sys: %.2f %%
       %%irq: %.2f %%
      %%soft: %.2f %%
     %%other: %.2f %%
  * Idle usage: %.2f %%
    %%iowait: %.2f %%
      %%idle: %.2f %%

`,
				100*cpu_usage.NumCore,
				100.0*float64(cpu_usage.NumCore)-cpu_usage.All.Idle-cpu_usage.All.Iowait,
				cpu_usage.All.User+cpu_usage.All.Nice,
				cpu_usage.All.Sys,
				cpu_usage.All.Hardirq,
				cpu_usage.All.Softirq,
				cpu_usage.All.Steal,
				cpu_usage.All.Idle+cpu_usage.All.Iowait,
				cpu_usage.All.Iowait, cpu_usage.All.Idle)
		}

		if freq_summary.HasData() {
			min_mhz, max_mhz := freq_summary.MinMaxCoreAvgMHz()
			fmt.Fprintf(out, `* Average CPU frequency: %.1f MHz
  * Per-core average: min %.1f MHz, max %.1f MHz (%d cores)

`,
				freq_summary.AvgMHz(), min_mhz, max_mhz, freq_summary.NumCore())
		}

		if disk_usage != nil {
			devices := []string{}

			for device, _ := range *disk_usage {
				if device != "total" {
					devices = append(devices, device)
				}
			}
			sort.Strings(devices)
			if len(devices) > 1 {
				devices = append(devices, "total")
			}

			for _, device := range devices {
				e := (*disk_usage)[device]
				fmt.Fprintf(out, `* Average DEVICE usage: %s
        read IOPS: %.2f
       write IOPS: %.2f
  read throughput: %.2f MB/s
 write throughput: %.2f MB/s
     read latency: %.1f usec
    write latency: %.1f usec
      read amount: %.2f MB
     write amount: %.2f MB

`,
					device,
					e.RdIops, e.WrIops,
					e.RdSecps*512.0/1024.0/1024.0, e.WrSecps*512.0/1024.0/1024.0,
					e.RdLatency*1000.0, e.WrLatency*1000.0,
					float64(e.RdSectors*512)/1024.0/1024.0,
					float64(e.WrSectors*512)/1024.0/1024.0)
			}
		}
	}

	return nil
}

// writeJSON serializes the finished printer and writes the resulting JSON to
// out. If serialization fails, the error is logged to stderr and returned so
// the caller can surface it; no partial or debug output is written to out.
func writeJSON(printer *projson.JsonPrinter, out io.Writer) error {
	str, err := printer.String()
	if err != nil {
		fmt.Fprintf(os.Stderr, "perfmonger: failed to serialize summary JSON: %v\n", err)
		return err
	}
	fmt.Fprintln(out, str)
	return nil
}
