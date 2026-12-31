package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Printer struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	DeviceURI   string `json:"device_uri,omitempty"`
	State       string `json:"state"`
}
type commandRunner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}
type execRunner struct{}

func (execRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, name, args...)
	command.Env = append(command.Environ(), "LC_ALL=C")
	return command.CombinedOutput()
}

type CUPSJob struct {
	ID             string
	Printer        string
	Status         string
	Source         string
	Raw            string
	IPP            *IPPJob
	FallbackReason string
}
type CUPSClient struct {
	runner               commandRunner
	available            func() bool
	queryWait, printWait time.Duration
	ippEndpoint          string
	httpClient           *http.Client
	fallbackLogger       func(string, ...any)
}

func NewCUPSClient(queryWait, printWait time.Duration) *CUPSClient {
	return &CUPSClient{runner: execRunner{}, available: detectCUPS, queryWait: queryWait, printWait: printWait, ippEndpoint: "http://localhost:631/jobs", fallbackLogger: log.Printf}
}
func detectCUPS() bool { _, err := exec.LookPath("lpstat"); return err == nil }
func (c *CUPSClient) Available() bool {
	if c.available != nil {
		return c.available()
	}
	return detectCUPS()
}
func (c *CUPSClient) queryTimeout() time.Duration {
	if c.queryWait <= 0 {
		return 5 * time.Second
	}
	return c.queryWait
}
func (c *CUPSClient) printTimeout() time.Duration {
	if c.printWait <= 0 {
		return 30 * time.Second
	}
	return c.printWait
}

func (c *CUPSClient) ListPrinters(parent context.Context) ([]Printer, error) {
	if !c.Available() {
		return nil, errors.New("CUPS 客户端未安装：找不到 lpstat")
	}
	ctx, cancel := context.WithTimeout(parent, c.queryTimeout())
	defer cancel()
	output, err := c.runner.Run(ctx, "lpstat", "-p", "-d", "-v")
	if err != nil {
		message := string(output)
		if strings.Contains(message, "No destinations added") || strings.Contains(message, "no system default destination") {
			return []Printer{}, nil
		}
		return nil, classifyCUPSError("查询打印机", output, err, ctx)
	}
	return parseLPStatOutput(string(output)), nil
}

func (c *CUPSClient) Ready(parent context.Context) (string, error) {
	printers, err := c.ListPrinters(parent)
	if err != nil {
		return "", err
	}
	if len(printers) == 0 {
		return "no_printers", nil
	}
	return "ready", nil
}

func parseLPStatOutput(output string) []Printer {
	printers := map[string]*Printer{}
	order := make([]string, 0)
	scanner := bufio.NewScanner(bytes.NewReader([]byte(output)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == "printer" {
			name := fields[1]
			state := "unknown"
			if strings.Contains(line, " is idle") {
				state = "idle"
			} else if strings.Contains(line, " is printing") {
				state = "printing"
			} else if strings.Contains(line, " disabled") {
				state = "disabled"
			}
			if _, exists := printers[name]; !exists {
				order = append(order, name)
			}
			printers[name] = &Printer{Name: name, DisplayName: name, State: state}
		}
		if len(fields) >= 4 && fields[0] == "device" && fields[1] == "for" {
			name := strings.TrimSuffix(fields[2], ":")
			printer, ok := printers[name]
			if !ok {
				printer = &Printer{Name: name, DisplayName: name, State: "unknown"}
				printers[name] = printer
				order = append(order, name)
			}
			printer.DeviceURI = strings.Join(fields[3:], " ")
		}
	}
	result := make([]Printer, 0, len(order))
	for _, name := range order {
		result = append(result, *printers[name])
	}
	return result
}

type PrintRequest struct {
	FileID        string       `json:"file_id"`
	Printer       string       `json:"printer"`
	Copies        int          `json:"copies"`
	Color         string       `json:"color"`
	Duplex        string       `json:"duplex"`
	Paper         string       `json:"paper,omitempty"`
	CustomPaper   *CustomPaper `json:"custom_paper,omitempty"`
	PaperType     string       `json:"paper_type,omitempty"`
	Tray          string       `json:"tray,omitempty"`
	Orientation   string       `json:"orientation,omitempty"`
	Scale         string       `json:"scale,omitempty"`
	ScalePercent  int          `json:"scale_percent,omitempty"`
	PageRanges    string       `json:"page_ranges,omitempty"`
	Margins       *Margins     `json:"margins,omitempty"`
	Watermark     *Watermark   `json:"watermark,omitempty"`
	Preset        string       `json:"preset,omitempty"`
	preparedPhoto bool
}

// Options returns the option-only subset (used to persist and retry jobs).
func (r PrintRequest) Options() PrintRequest {
	out := r
	out.FileID = ""
	out.Printer = ""
	return out
}

var cupsJobPattern = regexp.MustCompile(`request id is ([^ ]+)`)

func (c *CUPSClient) Print(parent context.Context, path string, request PrintRequest) (string, error) {
	if !c.Available() {
		return "", errors.New("CUPS 客户端未安装：无法提交打印任务")
	}
	ctx, cancel := context.WithTimeout(parent, c.printTimeout())
	defer cancel()
	args := []string{"-d", request.Printer, "-n", strconv.Itoa(request.Copies)}
	if request.preparedPhoto {
		args = append(args, "-o", "print-color-mode="+request.Color, "-o", "sides=one-sided", "-o", "print-scaling=none", "-o", "number-up=1", "-o", "orientation-requested=3", "-o", "nofit-to-page", "-o", "scaling=100")
	}
	if request.Color == "monochrome" {
		args = append(args, "-o", "ColorModel=Gray")
	}
	if request.Duplex == "long-edge" {
		args = append(args, "-o", "sides=two-sided-long-edge")
	}
	if request.Duplex == "short-edge" {
		args = append(args, "-o", "sides=two-sided-short-edge")
	}
	args = append(args, printOptionArgs(request)...)
	args = append(args, path)
	output, err := c.runner.Run(ctx, "lp", args...)
	if err != nil {
		return "", classifyCUPSError("提交打印", output, err, ctx)
	}
	match := cupsJobPattern.FindStringSubmatch(string(output))
	if len(match) != 2 {
		return "", errors.New("CUPS 返回中没有任务 ID")
	}
	return match[1], nil
}

func (c *CUPSClient) QueryJob(parent context.Context, jobID, printer string) (CUPSJob, error) {
	if !c.Available() {
		return CUPSJob{}, errors.New("CUPS 客户端未安装：无法查询任务")
	}
	ctx, cancel := context.WithTimeout(parent, c.queryTimeout())
	defer cancel()
	if c.ippEndpoint != "" {
		numericID := cupsNumericJobID(jobID)
		if numericID > 0 {
			ipp, ippErr := (&IPPClient{endpoint: c.ippEndpoint, httpClient: c.httpClient}).GetJobAttributes(ctx, fmt.Sprintf("ipp://localhost/jobs/%d", numericID), numericID)
			if ippErr == nil {
				if c.fallbackLogger != nil {
					c.fallbackLogger("IPP Get-Job-Attributes 成功：job=%s state=%s", jobID, ipp.State)
				}
				return CUPSJob{ID: jobID, Printer: printer, Status: ipp.State, Source: "ipp", Raw: "IPP Get-Job-Attributes", IPP: &ipp}, nil
			}
			if c.fallbackLogger != nil {
				c.fallbackLogger("IPP 查询失败，已回退 lpstat：%v", ippErr)
			}
			job, err := c.queryJobLPStat(ctx, jobID, printer)
			job.Source = "lpstat-fallback"
			if err == nil {
				job.FallbackReason = ippErr.Error()
			}
			return job, err
		}
		if c.fallbackLogger != nil {
			c.fallbackLogger("IPP 查询失败，已回退 lpstat：CUPS Job ID 无法解析为数字: %s", jobID)
		}
	}
	job, err := c.queryJobLPStat(ctx, jobID, printer)
	job.Source = "lpstat-fallback"
	return job, err
}

func cupsNumericJobID(jobID string) int {
	parts := strings.Split(jobID, "-")
	if len(parts) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(parts[len(parts)-1])
	return n
}

func (c *CUPSClient) queryJobLPStat(ctx context.Context, jobID, printer string) (CUPSJob, error) {
	activeOutput, err := c.runner.Run(ctx, "lpstat", "-W", "not-completed", "-o", printer)
	if err != nil {
		return CUPSJob{}, classifyCUPSError("查询未完成任务", activeOutput, err, ctx)
	}
	if job := findCUPSJob(string(activeOutput), jobID, printer); job.ID != "" {
		return job, nil
	}
	completedOutput, err := c.runner.Run(ctx, "lpstat", "-W", "completed", "-o", printer)
	if err != nil {
		return CUPSJob{}, classifyCUPSError("查询已完成任务", completedOutput, err, ctx)
	}
	if job := findCUPSJob(string(completedOutput), jobID, printer); job.ID != "" {
		if job.Status == JobQueued || job.Status == JobPrinting || job.Status == JobPaused {
			job.Status = JobCompleted
		}
		return job, nil
	}
	return CUPSJob{ID: jobID, Printer: printer, Status: JobUnknown}, nil
}

func findCUPSJob(output, jobID, printer string) CUPSJob {
	for _, raw := range strings.Split(output, "\n") {
		fields := strings.Fields(raw)
		if len(fields) == 0 {
			continue
		}
		if fields[0] != jobID && !strings.HasSuffix(fields[0], "-"+jobID) {
			continue
		}
		status := JobQueued
		lower := strings.ToLower(raw)
		if strings.Contains(lower, "printing") {
			status = JobPrinting
		}
		if strings.Contains(lower, "paused") || strings.Contains(lower, "hold") {
			status = JobPaused
		}
		if strings.Contains(lower, "cancel") {
			status = JobCancelled
		}
		if strings.Contains(lower, "abort") || strings.Contains(lower, "failed") || strings.Contains(lower, "error") {
			status = JobFailed
		}
		if strings.Contains(lower, "complete") {
			status = JobCompleted
		}
		return CUPSJob{ID: jobID, Printer: printer, Status: status, Raw: raw}
	}
	return CUPSJob{}
}

func (c *CUPSClient) ControlJob(parent context.Context, action, jobID string) error {
	if !c.Available() {
		return errors.New("CUPS 客户端未安装：无法控制任务")
	}
	ctx, cancel := context.WithTimeout(parent, c.printTimeout())
	defer cancel()
	var name string
	var args []string
	switch action {
	case "cancel":
		name, args = "cancel", []string{jobID}
	case "pause":
		name, args = "lp", []string{"-i", jobID, "-H", "hold"}
	case "resume":
		name, args = "lp", []string{"-i", jobID, "-H", "release"}
	default:
		return errors.New("不支持的任务控制操作")
	}
	output, err := c.runner.Run(ctx, name, args...)
	if err != nil {
		return classifyCUPSError("控制打印任务", output, err, ctx)
	}
	return nil
}

func classifyCUPSError(action string, output []byte, err error, ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%s超时：CUPS 或打印机无响应", action)
	}
	message := strings.TrimSpace(string(output))
	if len(message) > 500 {
		message = message[:500]
	}
	if message == "" {
		message = err.Error()
	}
	return fmt.Errorf("%s失败：%s", action, message)
}
