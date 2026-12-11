package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"github.com/hayamiz/perfmonger/core/cmd/perfmonger-core/plotformatter"
)

// plotCommand represents the plot command with direct field setting
type plotCommand struct {
	// Input data file
	DataFile string

	// Output options
	OffsetTime    float64
	OutputDir     string
	OutputType    string
	OutputPrefix  string
	SaveGpfiles   bool

	// Disk filtering options
	DiskOnly      string
	DiskOnlyRegex *regexp.Regexp

	// Plot mode options
	PlotReadOnly   bool
	PlotWriteOnly  bool
	PlotReadWrite  bool
	DiskPlotRead   bool
	DiskPlotWrite  bool

	// Advanced options
	DiskNumkeyThreshold int
	PlotIOPSMax        float64
	GnuplotBin         string
}

// newPlotCommandStruct creates plotCommand with Ruby-compatible defaults
func newPlotCommandStruct() *plotCommand {
	return &plotCommand{
		DataFile:            "",
		OffsetTime:          0.0,
		OutputDir:           ".",
		OutputType:          "pdf",
		OutputPrefix:        "",
		SaveGpfiles:         false,
		DiskOnly:           "",
		DiskOnlyRegex:      nil,
		PlotReadOnly:       false,
		PlotWriteOnly:      false,
		PlotReadWrite:      false,
		DiskPlotRead:       true,  // Default: plot read
		DiskPlotWrite:      true,  // Default: plot write
		DiskNumkeyThreshold: 10,
		PlotIOPSMax:        0.0,   // 0 = auto
		GnuplotBin:         "gnuplot",
	}
}

// validateAndSetDataFile validates the data file argument using cobra's PreRunE approach
func (cmd *plotCommand) validateAndSetDataFile(args []string) error {
	// Validate data file argument
	if len(args) == 0 {
		return fmt.Errorf("LOG_FILE argument is required")
	}

	cmd.DataFile = args[0]

	// Check if data file exists
	if _, err := os.Stat(cmd.DataFile); os.IsNotExist(err) {
		return fmt.Errorf("data file %q does not exist", cmd.DataFile)
	}

	return nil
}

// validateOptions performs validation using cobra's PreRunE approach
func (cmd *plotCommand) validateOptions() error {
	// Validate output type
	if cmd.OutputType != "pdf" && cmd.OutputType != "png" {
		return fmt.Errorf("output-type must be 'pdf' or 'png', got %q", cmd.OutputType)
	}

	// Compile disk-only regex if provided
	if cmd.DiskOnly != "" {
		regex, err := regexp.Compile(cmd.DiskOnly)
		if err != nil {
			return fmt.Errorf("invalid disk-only regex: %v", err)
		}
		cmd.DiskOnlyRegex = regex
	}

	// Handle plot mode flags
	if cmd.PlotReadOnly {
		cmd.DiskPlotRead = true
		cmd.DiskPlotWrite = false
	} else if cmd.PlotWriteOnly {
		cmd.DiskPlotRead = false
		cmd.DiskPlotWrite = true
	} else if cmd.PlotReadWrite {
		cmd.DiskPlotRead = true
		cmd.DiskPlotWrite = true
	}

	// Validate plot options
	if !cmd.DiskPlotRead && !cmd.DiskPlotWrite {
		return fmt.Errorf("at least one of read or write plotting must be enabled")
	}

	// Validate IOPS max
	if cmd.PlotIOPSMax < 0 {
		return fmt.Errorf("plot-iops-max cannot be negative")
	}

	// Validate disk numkey threshold
	if cmd.DiskNumkeyThreshold < 0 {
		return fmt.Errorf("plot-numkey-threshold cannot be negative")
	}

	return nil
}

// run executes the plot command with direct field access
func (cmd *plotCommand) run() error {
	if os.Getenv("PERFMONGER_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "[debug] running plot command with file: %s\n", cmd.DataFile)
	}

	return runPlotCommand(cmd)
}

// newPlotCommand creates the plot subcommand with direct cobra setting
func newPlotCommand() *cobra.Command {
	plotCmd := newPlotCommandStruct()

	cmd := &cobra.Command{
		Use:   "plot [options] LOG_FILE",
		Short: "Plot system performance graphs",
		Long:  `Plot system performance graphs from recorded performance data.`,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			// Validation moved to PreRunE for cobra integration
			if err := plotCmd.validateAndSetDataFile(args); err != nil {
				return err
			}
			return plotCmd.validateOptions()
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// Flag and argument errors were already reported (with usage)
			// by cobra. Failures from here on are runtime errors, so do
			// not print usage for them.
			cmd.SilenceUsage = true
			// Direct execution - no additional validation needed
			return plotCmd.run()
		},
	}

	// Direct cobra flag setting to plotCommand fields (no conversion needed)
	cmd.Flags().Float64Var(&plotCmd.OffsetTime, "offset-time", plotCmd.OffsetTime,
		"Offset time in seconds")
	cmd.Flags().StringVarP(&plotCmd.OutputDir, "output-dir", "o", plotCmd.OutputDir,
		"Output directory")
	cmd.Flags().StringVarP(&plotCmd.OutputType, "output-type", "T", plotCmd.OutputType,
		"Output type: pdf, png")
	cmd.Flags().StringVarP(&plotCmd.OutputPrefix, "prefix", "p", plotCmd.OutputPrefix,
		"Output file name prefix")
	cmd.Flags().BoolVarP(&plotCmd.SaveGpfiles, "save", "s", plotCmd.SaveGpfiles,
		"Save GNUPLOT and data files")
	cmd.Flags().StringVar(&plotCmd.DiskOnly, "disk-only", plotCmd.DiskOnly,
		"Select disk devices that match REGEX")

	// Plot mode flags
	cmd.Flags().BoolVar(&plotCmd.PlotReadOnly, "plot-read-only", plotCmd.PlotReadOnly,
		"Plot only READ performance for disks")
	cmd.Flags().BoolVar(&plotCmd.PlotWriteOnly, "plot-write-only", plotCmd.PlotWriteOnly,
		"Plot only WRITE performance for disks")
	cmd.Flags().BoolVar(&plotCmd.PlotReadWrite, "plot-read-write", plotCmd.PlotReadWrite,
		"Plot READ and WRITE performance for disks")

	// Advanced options
	cmd.Flags().IntVar(&plotCmd.DiskNumkeyThreshold, "plot-numkey-threshold", plotCmd.DiskNumkeyThreshold,
		"Turn off legends if disk count exceeds this")
	cmd.Flags().Float64Var(&plotCmd.PlotIOPSMax, "plot-iops-max", plotCmd.PlotIOPSMax,
		"Maximum of IOPS plot range (0=auto)")
	cmd.Flags().StringVar(&plotCmd.GnuplotBin, "with-gnuplot", plotCmd.GnuplotBin,
		"Path to gnuplot binary")

	cmd.SetUsageTemplate(subCommandUsageTemplate)
	return cmd
}

// runPlotCommand implements the actual plot functionality
func runPlotCommand(cmd *plotCommand) error {
	// Check if gnuplot is available
	if err := checkGnuplotAvailable(cmd.GnuplotBin); err != nil {
		return err
	}

	// Check if pdfcairo terminal is supported
	if cmd.OutputType == "pdf" {
		if err := checkPdfCairoSupported(cmd.GnuplotBin); err != nil {
			return err
		}
	}

	// Check if ImageMagick convert is available for non-PDF output
	if cmd.OutputType != "pdf" {
		if err := checkConvertAvailable(); err != nil {
			return err
		}
	}

	// Create temporary directory for data files
	tmpDir, err := os.MkdirTemp("", "perfmonger-plot-")
	if err != nil {
		return fmt.Errorf("failed to create temp directory: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Run plot-formatter to generate data files
	diskDat := filepath.Join(tmpDir, "disk.dat")
	cpuDat := filepath.Join(tmpDir, "cpu.dat") 
	memDat := filepath.Join(tmpDir, "mem.dat")

	meta, err := runPlotFormatter(cmd.DataFile, diskDat, cpuDat, memDat, cmd.DiskOnly)
	if err != nil {
		return err
	}

	// Generate plots
	if err := generatePlots(cmd, tmpDir, meta); err != nil {
		return err
	}

	return nil
}

// checkGnuplotAvailable checks if gnuplot binary is available
func checkGnuplotAvailable(gnuplotBin string) error {
	cmd := exec.Command("which", gnuplotBin)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("gnuplot not found")
	}
	return nil
}

// checkPdfCairoSupported checks if pdfcairo terminal is supported
func checkPdfCairoSupported(gnuplotBin string) error {
	// Execute gnuplot directly via argv (no shell) so that gnuplotBin is
	// always treated as a literal program path. This prevents shell
	// command injection and correctly handles paths containing spaces.
	cmd := exec.Command(gnuplotBin, "-e", "set terminal")
	cmd.Stdin = nil
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("pdfcairo is not supported by installed gnuplot")
	}
	if !strings.Contains(string(out), "pdfcairo") {
		return fmt.Errorf("pdfcairo is not supported by installed gnuplot")
	}
	return nil
}

// checkConvertAvailable checks if ImageMagick convert is available
func checkConvertAvailable() error {
	cmd := exec.Command("which", "convert")
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("convert(1) not found. ImageMagick is required for non-PDF output")
	}
	return nil
}

// runPlotFormatter runs the plot-formatter component to generate data files
func runPlotFormatter(dataFile, diskDat, cpuDat, memDat, diskOnly string) (*plotformatter.PlotMeta, error) {
	return plotformatter.RunDirect(&plotformatter.PlotFormatOption{
		PerfmongerFile: dataFile,
		DiskFile:       diskDat,
		CpuFile:        cpuDat,
		MemFile:        memDat,
		DiskOnly:       diskOnly,
	})
}

// generatePlots generates the actual plot files using gnuplot
func generatePlots(cmd *plotCommand, tmpDir string, meta *plotformatter.PlotMeta) error {
	duration := meta.EndTime - meta.StartTime
	diskDat := filepath.Join(tmpDir, "disk.dat")
	cpuDat := filepath.Join(tmpDir, "cpu.dat")

	// Disk IOPS plot
	if err := generateDiskIOPSPlot(cmd, tmpDir, diskDat, meta, duration); err != nil {
		return err
	}
	// Disk transfer plot
	if err := generateDiskTransferPlot(cmd, tmpDir, diskDat, meta, duration); err != nil {
		return err
	}
	// CPU plot
	if err := generateCPUPlot(cmd, tmpDir, cpuDat, meta, duration); err != nil {
		return err
	}
	// AllCPU plot
	if err := generateAllCPUPlot(cmd, tmpDir, cpuDat, meta, duration); err != nil {
		return err
	}

	// Copy data/gp files if --save
	if cmd.SaveGpfiles {
		names := []string{"disk.dat", "cpu.dat", "mem.dat", "disk-iops.gp", "disk-transfer.gp", "cpu.gp", "allcpu.gp"}
		if err := saveGpfiles(tmpDir, cmd.OutputDir, names); err != nil {
			return err
		}
	}

	return nil
}

// saveGpfiles copies the named files from srcDir to dstDir. Files that do not
// exist in srcDir are skipped silently (some plots may not have been
// generated). Any read or write error is propagated with context identifying
// the file that could not be saved.
func saveGpfiles(srcDir, dstDir string, names []string) error {
	for _, name := range names {
		src := filepath.Join(srcDir, name)
		if _, err := os.Stat(src); err != nil {
			// Source file was not generated; skip it.
			continue
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return fmt.Errorf("failed to read %q for saving: %w", src, err)
		}
		dst := filepath.Join(dstDir, name)
		if err := os.WriteFile(dst, data, 0644); err != nil {
			return fmt.Errorf("failed to save %q: %w", dst, err)
		}
	}
	return nil
}

func buildDiskPlotLines(diskDat string, meta *plotformatter.PlotMeta, cmd *plotCommand, yColRead, yColWrite int) string {
	var lines []string
	for _, dev := range meta.Disk.Devices {
		if cmd.DiskOnlyRegex != nil && !cmd.DiskOnlyRegex.MatchString(dev.Name) {
			continue
		}
		if cmd.DiskPlotRead {
			lines = append(lines, fmt.Sprintf(
				`"%s" ind %d usi 1:%d with lines lw 2 title "%s read"`,
				diskDat, dev.Idx, yColRead, dev.Name))
		}
		if cmd.DiskPlotWrite {
			lines = append(lines, fmt.Sprintf(
				`"%s" ind %d usi 1:%d with lines lw 2 title "%s write"`,
				diskDat, dev.Idx, yColWrite, dev.Name))
		}
	}
	return strings.Join(lines, ", \\\n     ")
}

func setKeyStmt(meta *plotformatter.PlotMeta, threshold int) string {
	if len(meta.Disk.Devices) > threshold {
		return "unset key"
	}
	return "set key below center"
}

// escapeGnuplotString escapes a string so that it can be safely embedded
// inside a gnuplot double-quoted string (e.g. the argument of `set output`).
// Gnuplot double-quoted strings use C-style escaping, so backslashes and
// double-quotes must be escaped. The backslash is escaped first to avoid
// double-escaping the backslashes introduced for double-quotes.
func escapeGnuplotString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func runGnuplot(cmd *plotCommand, gpFile string) error {
	c := exec.Command(cmd.GnuplotBin, gpFile)
	c.Stderr = os.Stderr
	return c.Run()
}

func generateDiskIOPSPlot(cmd *plotCommand, tmpDir, diskDat string, meta *plotformatter.PlotMeta, duration float64) error {
	gpFile := filepath.Join(tmpDir, "disk-iops.gp")
	outFile := filepath.Join(cmd.OutputDir, "disk-iops."+cmd.OutputType)

	plotLines := buildDiskPlotLines(diskDat, meta, cmd, 2, 3)
	if plotLines == "" {
		return nil
	}

	iopsMax := "*"
	if cmd.PlotIOPSMax > 0 {
		iopsMax = fmt.Sprintf("%g", cmd.PlotIOPSMax)
	}

	script := fmt.Sprintf(`set term pdfcairo enhanced color size 6in,2.5in
set title "IOPS"
set output "%s"
set xlabel "elapsed time [sec]"
set ylabel "IOPS"
set grid
set xrange [%g:%g]
set yrange [0:%s]
%s

plot %s
`, escapeGnuplotString(outFile), cmd.OffsetTime, duration, iopsMax, setKeyStmt(meta, cmd.DiskNumkeyThreshold), plotLines)

	if err := os.WriteFile(gpFile, []byte(script), 0644); err != nil {
		return err
	}
	return runGnuplot(cmd, gpFile)
}

func generateDiskTransferPlot(cmd *plotCommand, tmpDir, diskDat string, meta *plotformatter.PlotMeta, duration float64) error {
	gpFile := filepath.Join(tmpDir, "disk-transfer.gp")
	outFile := filepath.Join(cmd.OutputDir, "disk-transfer."+cmd.OutputType)

	plotLines := buildDiskPlotLines(diskDat, meta, cmd, 4, 5)
	if plotLines == "" {
		return nil
	}

	script := fmt.Sprintf(`set term pdfcairo enhanced color size 6in,2.5in
set title "Transfer rate"
set output "%s"
set xlabel "elapsed time [sec]"
set ylabel "transfer rate [MB/s]"
set grid
set xrange [%g:%g]
set yrange [0:*]
%s

plot %s
`, escapeGnuplotString(outFile), cmd.OffsetTime, duration, setKeyStmt(meta, cmd.DiskNumkeyThreshold), plotLines)

	if err := os.WriteFile(gpFile, []byte(script), 0644); err != nil {
		return err
	}
	return runGnuplot(cmd, gpFile)
}

func generateCPUPlot(cmd *plotCommand, tmpDir, cpuDat string, meta *plotformatter.PlotMeta, duration float64) error {
	gpFile := filepath.Join(tmpDir, "cpu.gp")
	outFile := filepath.Join(cmd.OutputDir, "cpu."+cmd.OutputType)

	script := fmt.Sprintf(`set term pdfcairo enhanced color size 6in,2.5in
set title "CPU usage (max: %d%%)"
set output "%s"
set key outside center bottom horizontal
set xlabel "elapsed time [sec]"
set ylabel "CPU usage"
set grid
set xrange [%g:%g]
set yrange [0:*]

plot "%s" ind 0 usi 1:($2+$3+$4+$5+$6+$7+$8+$9) with filledcurve x1 lw 0 lc 1 title "%%usr", \
     "%s" ind 0 usi 1:($3+$4+$5+$6+$7+$8+$9) with filledcurve x1 lw 0 lc 2 title "%%nice", \
     "%s" ind 0 usi 1:($4+$5+$6+$7+$8+$9) with filledcurve x1 lw 0 lc 3 title "%%sys", \
     "%s" ind 0 usi 1:($5+$6+$7+$8+$9) with filledcurve x1 lw 0 lc 4 title "%%iowait", \
     "%s" ind 0 usi 1:($6+$7+$8+$9) with filledcurve x1 lw 0 lc 5 title "%%hardirq", \
     "%s" ind 0 usi 1:($7+$8+$9) with filledcurve x1 lw 0 lc 6 title "%%softirq", \
     "%s" ind 0 usi 1:($8+$9) with filledcurve x1 lw 0 lc 7 title "%%steal", \
     "%s" ind 0 usi 1:($9) with filledcurve x1 lw 0 lc 8 title "%%guest"
`, meta.Cpu.NumCore*100, escapeGnuplotString(outFile), cmd.OffsetTime, duration,
		cpuDat, cpuDat, cpuDat, cpuDat, cpuDat, cpuDat, cpuDat, cpuDat)

	if err := os.WriteFile(gpFile, []byte(script), 0644); err != nil {
		return err
	}
	return runGnuplot(cmd, gpFile)
}

func generateAllCPUPlot(cmd *plotCommand, tmpDir, cpuDat string, meta *plotformatter.PlotMeta, duration float64) error {
	gpFile := filepath.Join(tmpDir, "allcpu.gp")
	outFile := filepath.Join(cmd.OutputDir, "allcpu."+cmd.OutputType)
	nrCPU := meta.Cpu.NumCore

	plotHeight := 8.0
	if nrCPU > 8 {
		plotHeight += float64(nrCPU-8) * 0.5
	}
	legendHeight := 0.06
	cellHeight := (1.0 - legendHeight) / float64(nrCPU)

	var sb strings.Builder
	fmt.Fprintf(&sb, "set term pdfcairo color enhanced size 8.5inch, %.1finch\n", plotHeight)
	fmt.Fprintf(&sb, "set output \"%s\"\n", escapeGnuplotString(outFile))
	sb.WriteString("set size 1.0, 1.0\nset multiplot\nset grid\n")
	fmt.Fprintf(&sb, "set xrange [%g:%g]\nset yrange [0:101]\n", cmd.OffsetTime, duration)

	for i := 0; i < nrCPU; i++ {
		ypos := legendHeight + float64(nrCPU-1-i)*cellHeight
		fmt.Fprintf(&sb, "\nset title 'cpu %d' offset -61,-3 font 'Arial,16'\n", i)
		sb.WriteString("unset key\n")
		fmt.Fprintf(&sb, "set origin 0.0, %f\nset size 1.0, %f\n", ypos, cellHeight)
		sb.WriteString("set rmargin 2\nset lmargin 12\nset tmargin 0.5\nset bmargin 0.5\n")
		sb.WriteString("set xtics offset 0.0,0.5\nset ytics offset 0.5,0\nset style fill noborder\n")

		ind := i + 1 // ind 0 = aggregate, ind 1..N = per-core
		fmt.Fprintf(&sb, `plot "%s" ind %d usi 1:($2+$3+$4+$5+$6+$7+$8+$9) with filledcurve x1 lw 0 lc 1 title "%%usr", \
     "%s" ind %d usi 1:($3+$4+$5+$6+$7+$8+$9) with filledcurve x1 lw 0 lc 2 title "%%nice", \
     "%s" ind %d usi 1:($4+$5+$6+$7+$8+$9) with filledcurve x1 lw 0 lc 3 title "%%sys", \
     "%s" ind %d usi 1:($5+$6+$7+$8+$9) with filledcurve x1 lw 0 lc 4 title "%%iowait", \
     "%s" ind %d usi 1:($6+$7+$8+$9) with filledcurve x1 lw 0 lc 5 title "%%hardirq", \
     "%s" ind %d usi 1:($7+$8+$9) with filledcurve x1 lw 0 lc 6 title "%%softirq", \
     "%s" ind %d usi 1:($8+$9) with filledcurve x1 lw 0 lc 7 title "%%steal", \
     "%s" ind %d usi 1:($9) with filledcurve x1 lw 0 lc 8 title "%%guest"
`,
			cpuDat, ind, cpuDat, ind, cpuDat, ind, cpuDat, ind,
			cpuDat, ind, cpuDat, ind, cpuDat, ind, cpuDat, ind)
	}

	// Legend at bottom
	sb.WriteString("\nunset title\nset key center center horizontal font \"Arial,14\"\n")
	fmt.Fprintf(&sb, "set origin 0.0, 0.0\nset size 1.0, %f\n", legendHeight)
	sb.WriteString("set rmargin 0\nset lmargin 0\nset tmargin 0\nset bmargin 0\n")
	sb.WriteString("unset tics\nset border 0\nset yrange [0:1]\n")
	sb.WriteString("set xlabel \"elapsed time [sec]\"\n")
	sb.WriteString(`plot -1 with filledcurve x1 lw 0 lc 1 title "%usr", \
     -1 with filledcurve x1 lw 0 lc 2 title "%nice", \
     -1 with filledcurve x1 lw 0 lc 3 title "%sys", \
     -1 with filledcurve x1 lw 0 lc 4 title "%iowait", \
     -1 with filledcurve x1 lw 0 lc 5 title "%hardirq", \
     -1 with filledcurve x1 lw 0 lc 6 title "%softirq", \
     -1 with filledcurve x1 lw 0 lc 7 title "%steal", \
     -1 with filledcurve x1 lw 0 lc 8 title "%guest"
`)
	sb.WriteString("\nunset multiplot\n")

	if err := os.WriteFile(gpFile, []byte(sb.String()), 0644); err != nil {
		return err
	}
	return runGnuplot(cmd, gpFile)
}