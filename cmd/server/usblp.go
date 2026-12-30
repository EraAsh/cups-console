package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// USBClaim describes a USB interface currently bound to the kernel usblp
// driver. On multifunction Brother devices usblp grabs the printer interface
// and blocks SANE's libusb access to the scanner, which makes scans time out.
type USBClaim struct {
	Interface string `json:"interface"`
	Vendor    string `json:"vendor"`
	Product   string `json:"product"`
	Name      string `json:"name,omitempty"`
}

func sysfsRoot() string {
	if v := os.Getenv("CUPS_CONSOLE_SYSFS"); v != "" {
		return v
	}
	return "/sys"
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// usblpClaims returns interfaces currently bound to usblp, read from sysfs.
// It never reads serial numbers.
func usblpClaims() []USBClaim {
	devDir := filepath.Join(sysfsRoot(), "bus", "usb", "devices")
	entries, err := os.ReadDir(devDir)
	if err != nil {
		return nil
	}
	claims := []USBClaim{}
	for _, e := range entries {
		name := e.Name()
		if !strings.Contains(name, ":") {
			continue
		}
		target, err := os.Readlink(filepath.Join(devDir, name, "driver"))
		if err != nil || filepath.Base(target) != "usblp" {
			continue
		}
		parent := name[:strings.Index(name, ":")]
		base := filepath.Join(devDir, parent)
		claims = append(claims, USBClaim{
			Interface: name,
			Vendor:    readTrim(filepath.Join(base, "idVendor")),
			Product:   readTrim(filepath.Join(base, "idProduct")),
			Name:      readTrim(filepath.Join(base, "product")),
		})
	}
	return claims
}

func usblpHint() string {
	claims := usblpClaims()
	if len(claims) == 0 {
		return ""
	}
	parts := make([]string, 0, len(claims))
	for _, c := range claims {
		parts = append(parts, fmt.Sprintf("%s:%s (%s)", c.Vendor, c.Product, c.Interface))
	}
	return "检测到 usblp 驱动占用 USB 接口 " + strings.Join(parts, ", ") + "，扫描仪无法访问；请安装 udev 规则自动解绑 usblp，或手动执行 echo <接口> > /sys/bus/usb/drivers/usblp/unbind"
}

func withUSBLPHint(err error) error {
	if err == nil {
		return nil
	}
	hint := usblpHint()
	if hint == "" {
		return err
	}
	return fmt.Errorf("%v；%s", err, hint)
}
