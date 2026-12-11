package player

import (
	"bufio"
	"encoding/gob"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"syscall"

	projson "github.com/hayamiz/go-projson"
	ss "github.com/hayamiz/perfmonger/core/internal/perfmonger"
)

// PlayerOption represents all options for the player component
// This struct is now public for direct use by cobra commands
type PlayerOption struct {
	Logfile       string
	Color         bool
	Pretty        bool
	DiskOnly      string
	DiskOnlyRegex *regexp.Regexp
}

func showCpuStat(printer *projson.JsonPrinter, prev_rec *ss.StatRecord, cur_rec *ss.StatRecord) error {
	cusage, err := ss.GetCpuUsage(prev_rec.Cpu, cur_rec.Cpu)
	if err != nil {
		return err
	}

	printer.PutKey("cpu")
	cusage.WriteJsonTo(printer)

	return nil
}

func showCpuFreqStat(printer *projson.JsonPrinter, cur_rec *ss.StatRecord) {
	printer.PutKey("cpufreq")
	cur_rec.CpuFreq.WriteJsonTo(printer)
}

func showInterruptStat(printer *projson.JsonPrinter, prev_rec *ss.StatRecord, cur_rec *ss.StatRecord) error {
	intr_usage, err := ss.GetInterruptUsage(
		prev_rec.Time, prev_rec.Interrupt,
		cur_rec.Time, cur_rec.Interrupt)
	if err != nil {
		return err
	}

	printer.PutKey("intr")
	intr_usage.WriteJsonTo(printer)

	return nil
}

func showDiskStat(printer *projson.JsonPrinter, prev_rec *ss.StatRecord, cur_rec *ss.StatRecord, disk_only_regex *regexp.Regexp, option *PlayerOption) error {
	dusage, err := ss.GetDiskUsage1(
		prev_rec.Time, prev_rec.Disk,
		cur_rec.Time, cur_rec.Disk,
		option.DiskOnlyRegex)
	if err != nil {
		return err
	}

	printer.PutKey("disk")

	dusage.WriteJsonTo(printer)

	return nil
}

func showNetStat(printer *projson.JsonPrinter, prev_rec *ss.StatRecord, cur_rec *ss.StatRecord) error {
	dusage, err := ss.GetNetUsage(
		prev_rec.Time, prev_rec.Net,
		cur_rec.Time, cur_rec.Net,
	)
	if err != nil {
		return err
	}

	printer.PutKey("net")

	dusage.WriteJsonTo(printer)

	return nil
}

func showMemStat(printer *projson.JsonPrinter, cur_rec *ss.StatRecord) error {
	musage, err := ss.GetMemUsage(cur_rec.Mem)
	if err != nil {
		return err
	}

	printer.PutKey("mem")

	musage.WriteJsonTo(printer)

	return nil
}

// showStat renders cur_rec as one JSON object. init_rec is the first record of
// the log and is the baseline for elapsed_time.
func showStat(printer *projson.JsonPrinter, init_rec *ss.StatRecord, prev_rec *ss.StatRecord, cur_rec *ss.StatRecord,
	disk_only_regex *regexp.Regexp, option *PlayerOption) error {

	printer.Reset()
	if option.Pretty {
		printer.SetStyle(projson.SmartStyle)
	}
	if option.Color {
		printer.SetColor(true)
	}

	printer.BeginObject()
	printer.PutKey("time")
	printer.PutFloatFmt(float64(cur_rec.Time.UnixNano())/1e9, "%.3f")
	printer.PutKey("elapsed_time")
	printer.PutFloatFmt((float64(cur_rec.Time.UnixNano())-float64(init_rec.Time.UnixNano()))/1e9,
		"%.3f")

	if cur_rec.Cpu != nil {
		err := showCpuStat(printer, prev_rec, cur_rec)
		if err != nil {
			return err
		}
	}
	if cur_rec.CpuFreq != nil {
		showCpuFreqStat(printer, cur_rec)
	}
	if cur_rec.Interrupt != nil {
		err := showInterruptStat(printer, prev_rec, cur_rec)
		if err != nil {
			return err
		}
	}
	if cur_rec.Disk != nil {
		err := showDiskStat(printer, prev_rec, cur_rec, disk_only_regex, option)
		if err != nil {
			return err
		}
	}
	if cur_rec.Net != nil {
		err := showNetStat(printer, prev_rec, cur_rec)
		if err != nil {
			return err
		}
	}
	if cur_rec.Mem != nil {
		err := showMemStat(printer, cur_rec)
		if err != nil {
			return err
		}
	}

	printer.FinishObject()

	return nil
}

func parseArgs(args []string, option *PlayerOption) error {
	fs := flag.NewFlagSet("player", flag.ExitOnError)
	
	fs.BoolVar(&option.Color, "color", false, "Use colored JSON output")
	fs.BoolVar(&option.Pretty, "pretty", false, "Use human readable JSON output")
	fs.StringVar(&option.DiskOnly, "disk-only", "", "Select disk devices by regex")

	fs.Parse(args)

	option.DiskOnlyRegex = nil

	if option.DiskOnly != "" {
		var err error
		option.DiskOnlyRegex, err = regexp.Compile(option.DiskOnly)
		if err != nil {
			return fmt.Errorf("invalid --disk-only regex %q: %w", option.DiskOnly, err)
		}
	}

	if len(fs.Args()) < 1 {
		option.Logfile = "-"
	} else {
		option.Logfile = fs.Arg(0)
	}

	return nil
}

// NewPlayerOption creates a PlayerOption with default values
func NewPlayerOption() *PlayerOption {
	return &PlayerOption{
		Logfile:       "-",
		Color:         false,
		Pretty:        false,
		DiskOnly:      "",
		DiskOnlyRegex: nil,
	}
}

// RunWithOption executes the player with the provided options
// This is the preferred API that uses direct execution (no double argument parsing)
func RunWithOption(option *PlayerOption) error {
	// Call the direct execution function (no args conversion needed)
	return RunDirect(option)
}

func Run(args []string) error {
	option := NewPlayerOption()

	if err := parseArgs(args, option); err != nil {
		return err
	}

	// Call the direct execution function
	return RunDirect(option)
}

// writeRecord writes a single JSON record (with a trailing newline) to out and
// flushes it. The WriteString error is captured in a distinct variable and
// checked before Flush so write failures (e.g. a broken pipe or a full disk)
// are surfaced rather than swallowed by variable shadowing.
func writeRecord(out *bufio.Writer, str string) error {
	if _, writeErr := out.WriteString(str + "\n"); writeErr != nil {
		return writeErr
	}
	return out.Flush()
}

// RunDirect executes the player with the provided PlayerOption directly
// This avoids the double conversion: PlayerOption -> args -> parseArgs -> PlayerOption
// Failures to open or decode the log are returned as errors. EPIPE from a
// non-stdout writer is a clean exit and returns nil; on the real CLI, a broken
// pipe on stdout terminates the process with SIGPIPE instead.
func RunDirect(option *PlayerOption) error {
	return runDirect(option, os.Stdout)
}

// runDirect is RunDirect with the output destination made explicit so that
// tests can capture the JSON stream and inject write failures.
func runDirect(option *PlayerOption, stdout io.Writer) error {
	// Compile --disk-only here for callers (e.g., cobra) that set DiskOnly as
	// a string without populating DiskOnlyRegex.
	if option.DiskOnlyRegex == nil && option.DiskOnly != "" {
		re, err := regexp.Compile(option.DiskOnly)
		if err != nil {
			return fmt.Errorf("invalid --disk-only regex %q: %w", option.DiskOnly, err)
		}
		option.DiskOnlyRegex = re
	}

	var in *os.File
	var out *bufio.Writer

	if option.Logfile == "-" {
		in = os.Stdin
	} else {
		f, err := os.Open(option.Logfile)
		if err != nil {
			return fmt.Errorf("open log file: %w", err)
		}
		in = f
		defer f.Close()
	}
	input_reader, err := ss.NewPerfmongerLogReader(in)
	if err != nil {
		return fmt.Errorf("read log: %w", err)
	}
	defer input_reader.Close()
	dec := gob.NewDecoder(input_reader)

	out = bufio.NewWriter(stdout)

	var cheader ss.CommonHeader
	var pheader ss.PlatformHeader
	var records = make([]ss.StatRecord, 2)
	curr := 0

	err = dec.Decode(&cheader)
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return fmt.Errorf("decode common header: %w", err)
	}
	// Surface any recording metadata on stderr so it does not corrupt the
	// newline-delimited JSON record stream on stdout. Printed only when present.
	for _, k := range cheader.SortedMetaKeys() {
		fmt.Fprintf(os.Stderr, "# meta: %s = %s\n", k, cheader.Meta[k])
	}
	err = dec.Decode(&pheader)
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return fmt.Errorf("decode platform header: %w", err)
	}

	// read first record
	err = dec.Decode(&records[curr])
	if err == io.EOF {
		return nil
	} else if err != nil {
		return fmt.Errorf("decode first record: %w", err)
	}
	init_rec := records[curr]
	curr ^= 1

	printer := projson.NewPrinter()
	for {
		prev_rec := &records[curr^1]
		cur_rec := &records[curr]

		err = dec.Decode(cur_rec)
		if err == io.EOF {
			break
		} else if err != nil {
			return fmt.Errorf("decode record: %w", err)
		}

		err = showStat(printer, &init_rec, prev_rec, cur_rec, option.DiskOnlyRegex, option)
		if err != nil {
			printer.Reset()
			fmt.Fprintln(os.Stderr, "skip by err")
			continue
		}

		if str, perr := printer.String(); perr != nil {
			fmt.Println("error", perr)
			fmt.Println(str)
		} else {
			err = writeRecord(out, str)
			if err != nil {
				if errors.Is(err, syscall.EPIPE) {
					// The reader went away: not a failure. This applies to
					// non-stdout writers (library callers, tests via runDirect).
					// On the real CLI, the Go runtime turns EPIPE on fd 1 into
					// SIGPIPE and the process dies before reaching this branch.
					return nil
				}
				return fmt.Errorf("write record: %w", err)
			}
		}

		printer.Reset()

		curr ^= 1
	}

	return nil
}