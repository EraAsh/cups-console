package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

type Printer struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	DeviceURI   string `json:"device_uri,omitempty"`
	State       string `json:"state"`
}

type commandRunner interface {
	Run(name string, args ...string) ([]byte, error)
}

type execRunner struct{}

func (execRunner) Run(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

type CUPSClient struct {
	runner    commandRunner
	available func() bool
}

func NewCUPSClient() *CUPSClient { return &CUPSClient{runner: execRunner{}, available: detectCUPS} }

func detectCUPS() bool {
	_, err := exec.LookPath("lpstat")
	return err == nil
}

func (c *CUPSClient) Available() bool {
	if c.available != nil {
		return c.available()
	}
	return detectCUPS()
}

func (c *CUPSClient) ListPrinters() ([]Printer, error) {
	if !c.Available() {
		return nil, errors.New("CUPS 未安装：找不到 lpstat")
	}
	if c.runner == nil {
		c.runner = execRunner{}
	}
	output, err := c.runner.Run("lpstat", "-p", "-d", "-v")
	if err != nil {
		return nil, fmt.Errorf("CUPS 查询失败：%s", cleanCommandError(output, err))
	}
	return parseLPStatOutput(string(output)), nil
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
			printers[name] = &Printer{Name: name, DisplayName: name, State: state}
			order = append(order, name)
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
	FileID  string `json:"file_id"`
	Printer string `json:"printer"`
	Copies  int    `json:"copies"`
	Color   string `json:"color"`
	Duplex  string `json:"duplex"`
}

func (c *CUPSClient) Print(path string, request PrintRequest) (string, error) {
	if !c.Available() {
		return "", errors.New("CUPS 未安装：无法提交打印任务")
	}
	if c.runner == nil {
		c.runner = execRunner{}
	}
	args := []string{"-d", request.Printer, "-n", strconv.Itoa(request.Copies)}
	if request.Color == "monochrome" {
		args = append(args, "-o", "ColorModel=Gray")
	}
	if request.Duplex == "long-edge" {
		args = append(args, "-o", "sides=two-sided-long-edge")
	} else if request.Duplex == "short-edge" {
		args = append(args, "-o", "sides=two-sided-short-edge")
	}
	args = append(args, path)
	output, err := c.runner.Run("lp", args...)
	if err != nil {
		return "", fmt.Errorf("打印提交失败：%s", cleanCommandError(output, err))
	}
	return strings.TrimSpace(string(output)), nil
}

func cleanCommandError(output []byte, err error) string {
	message := strings.TrimSpace(string(output))
	if message == "" {
		return err.Error()
	}
	return message
}
