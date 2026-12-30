package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	ippTagInteger       byte = 0x21
	ippTagBoolean       byte = 0x22
	ippTagEnum          byte = 0x23
	ippTagText          byte = 0x41
	ippTagName          byte = 0x42
	ippTagKeyword       byte = 0x44
	ippTagURI           byte = 0x45
	ippTagCharset       byte = 0x47
	ippTagLanguage      byte = 0x48
	ippTagDateTime      byte = 0x31
	ippTagResolution    byte = 0x32
	ippTagRange         byte = 0x33
	ippTagCollection    byte = 0x34
	ippTagEndCollection byte = 0x37
	ippTagEnd           byte = 0x03
)

type ippInvalidValue struct {
	Tag    byte
	Length int
}

type ippAttribute struct {
	name  string
	tag   byte
	value any
}

type IPPJob struct {
	ID               string
	State            string
	Reasons          []string
	PrinterURI       string
	Name             string
	ImpressionsDone  int
	TimeAtCreation   time.Time
	TimeAtProcessing time.Time
	TimeAtCompleted  time.Time
}

type IPPClient struct {
	endpoint   string
	httpClient *http.Client
}

func mapIPPJobState(state uint16, reasons []string) string {
	switch state {
	case 3:
		return JobQueued
	case 4:
		return JobPaused
	case 5:
		return JobPrinting
	case 6:
		for _, reason := range reasons {
			if reason == "job-aborted" {
				return JobFailed
			}
			if reason == "job-canceled" || reason == "job-cancelled" {
				return JobCancelled
			}
		}
		return JobPaused
	case 7:
		return JobCancelled
	case 8:
		return JobFailed
	case 9:
		return JobCompleted
	default:
		return JobUnknown
	}
}

func (c *IPPClient) GetJobAttributes(ctx context.Context, jobURI string, jobID int) (IPPJob, error) {
	if c == nil || c.endpoint == "" {
		return IPPJob{}, errors.New("IPP endpoint is not configured")
	}
	body := makeIPPRequest(0x0009, 1, []ippAttribute{
		{name: "attributes-charset", tag: ippTagCharset, value: "utf-8"},
		{name: "attributes-natural-language", tag: ippTagLanguage, value: "en"},
		{name: "job-uri", tag: ippTagURI, value: jobURI},
		{name: "requested-attributes", tag: ippTagKeyword, value: "job-state"},
		{name: "requested-attributes", tag: ippTagKeyword, value: "job-state-reasons"},
		{name: "requested-attributes", tag: ippTagKeyword, value: "job-printer-uri"},
		{name: "requested-attributes", tag: ippTagKeyword, value: "job-name"},
		{name: "requested-attributes", tag: ippTagKeyword, value: "job-impressions-completed"},
		{name: "requested-attributes", tag: ippTagKeyword, value: "time-at-creation"},
		{name: "requested-attributes", tag: ippTagKeyword, value: "time-at-processing"},
		{name: "requested-attributes", tag: ippTagKeyword, value: "time-at-completed"},
	})
	httpClient := c.httpClient
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return IPPJob{}, err
	}
	req.Header.Set("Content-Type", "application/ipp")
	resp, err := httpClient.Do(req)
	if err != nil {
		return IPPJob{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return IPPJob{}, fmt.Errorf("IPP HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return IPPJob{}, err
	}
	return parseIPPJobResponse(data)
}

func makeIPPRequest(operation uint16, requestID uint32, attrs []ippAttribute) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint16(0x0200))
	_ = binary.Write(&b, binary.BigEndian, operation)
	_ = binary.Write(&b, binary.BigEndian, requestID)
	b.WriteByte(0x01)
	previousName := ""
	for _, attr := range attrs {
		withName := attr.name != previousName
		writeIPPAttribute(&b, attr, withName)
		previousName = attr.name
	}
	b.WriteByte(ippTagEnd)
	return b.Bytes()
}

func makeIPPResponse(status uint16, attrs []ippAttribute) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint16(0x0200))
	_ = binary.Write(&b, binary.BigEndian, status)
	_ = binary.Write(&b, binary.BigEndian, uint32(1))
	b.WriteByte(0x02)
	previousName := ""
	for _, attr := range attrs {
		withName := attr.name != previousName
		writeIPPAttribute(&b, attr, withName)
		previousName = attr.name
	}
	b.WriteByte(ippTagEnd)
	return b.Bytes()
}

func writeIPPAttribute(b *bytes.Buffer, attr ippAttribute, withName bool) {
	b.WriteByte(attr.tag)
	name := []byte(attr.name)
	if !withName {
		name = nil
	}
	_ = binary.Write(b, binary.BigEndian, uint16(len(name)))
	b.Write(name)
	value := ippValueBytes(attr)
	_ = binary.Write(b, binary.BigEndian, uint16(len(value)))
	b.Write(value)
}

func ippValueBytes(attr ippAttribute) []byte {
	switch value := attr.value.(type) {
	case uint32:
		out := make([]byte, 4)
		binary.BigEndian.PutUint32(out, value)
		return out
	case uint16:
		out := make([]byte, 2)
		binary.BigEndian.PutUint16(out, value)
		return out
	case bool:
		if value {
			return []byte{1}
		}
		return []byte{0}
	case ippResolution:
		out := make([]byte, 9)
		binary.BigEndian.PutUint32(out[:4], uint32(value.X))
		binary.BigEndian.PutUint32(out[4:8], uint32(value.Y))
		if value.Unit == "dpcm" {
			out[8] = 4
		} else {
			out[8] = 3
		}
		return out
	case ippRange:
		out := make([]byte, 8)
		binary.BigEndian.PutUint32(out[:4], uint32(value.Min))
		binary.BigEndian.PutUint32(out[4:8], uint32(value.Max))
		return out
	case int:
		out := make([]byte, 4)
		binary.BigEndian.PutUint32(out, uint32(value))
		return out
	case []byte:
		return value
	default:
		return []byte(fmt.Sprint(value))
	}
}

func parseIPPJobResponse(data []byte) (IPPJob, error) {
	if len(data) < 8 {
		return IPPJob{}, errors.New("IPP response too short")
	}
	status := binary.BigEndian.Uint16(data[2:4])
	if status >= 0x0400 {
		return IPPJob{}, fmt.Errorf("IPP operation failed: 0x%04x", status)
	}
	attrs, err := parseIPPAttributes(data[8:])
	if err != nil {
		return IPPJob{}, err
	}
	job := IPPJob{}
	if value, ok := attrs["job-state"]; ok {
		state, ok := value[0].(uint32)
		if !ok {
			return IPPJob{}, errors.New("IPP job-state has invalid type")
		}
		job.State = mapIPPJobState(uint16(state), stringValues(attrs["job-state-reasons"]))
	} else {
		return IPPJob{}, errors.New("IPP response missing job-state")
	}
	job.Reasons = stringValues(attrs["job-state-reasons"])
	job.PrinterURI = firstString(attrs["job-printer-uri"])
	job.Name = firstString(attrs["job-name"])
	if value, ok := attrs["job-impressions-completed"]; ok && len(value) > 0 {
		switch n := value[0].(type) {
		case int:
			job.ImpressionsDone = n
		case uint32:
			job.ImpressionsDone = int(n)
		}
	}
	job.TimeAtCreation = firstTime(attrs["time-at-creation"])
	job.TimeAtProcessing = firstTime(attrs["time-at-processing"])
	job.TimeAtCompleted = firstTime(attrs["time-at-completed"])
	return job, nil
}

func parseIPPAttributes(data []byte) (map[string][]any, error) {
	if len(data) > 1<<20 {
		return nil, errors.New("IPP response exceeds 1 MiB")
	}
	attrs := make(map[string][]any)
	var name string
	collectionDepth := 0
	for len(data) > 0 {
		tag := data[0]
		data = data[1:]
		if tag == ippTagEnd {
			if collectionDepth != 0 {
				return nil, errors.New("IPP collection not closed")
			}
			return attrs, nil
		}
		if tag < 0x10 {
			continue
		}
		if len(data) < 2 {
			return nil, errors.New("IPP attribute name length missing")
		}
		nameLen := int(binary.BigEndian.Uint16(data[:2]))
		data = data[2:]
		if len(data) < nameLen+2 {
			return nil, errors.New("IPP attribute truncated")
		}
		if nameLen > 0 {
			name = string(data[:nameLen])
		}
		data = data[nameLen:]
		valueLen := int(binary.BigEndian.Uint16(data[:2]))
		data = data[2:]
		if len(data) < valueLen {
			return nil, errors.New("IPP attribute value truncated")
		}
		value := append([]byte(nil), data[:valueLen]...)
		data = data[valueLen:]
		if tag == ippTagEndCollection {
			if collectionDepth == 0 {
				return nil, errors.New("IPP unexpected end collection")
			}
			collectionDepth--
			continue
		}
		if tag == ippTagCollection {
			collectionDepth++
			if collectionDepth > 8 {
				return nil, errors.New("IPP collection nesting too deep")
			}
		}
		attrs[name] = append(attrs[name], decodeIPPValue(tag, value))
	}
	return nil, errors.New("IPP response missing end tag")
}
func decodeIPPValue(tag byte, value []byte) any {
	if tag == ippTagBoolean && len(value) == 1 {
		return value[0] != 0
	}
	if tag == ippTagBoolean {
		return ippInvalidValue{Tag: tag, Length: len(value)}
	}
	if tag == ippTagInteger && len(value) == 4 {
		return int(int32(binary.BigEndian.Uint32(value)))
	}
	if tag == ippTagInteger {
		return ippInvalidValue{Tag: tag, Length: len(value)}
	}
	if tag == ippTagEnum && len(value) == 4 {
		return binary.BigEndian.Uint32(value)
	}
	if tag == ippTagEnum {
		return ippInvalidValue{Tag: tag, Length: len(value)}
	}
	if tag == ippTagDateTime && len(value) == 11 {
		year := int(binary.BigEndian.Uint16(value[:2]))
		zoneSign := int8(value[9])
		offset := int(value[10]) * 60
		if zoneSign < 0 {
			offset = -offset
		}
		return time.Date(year, time.Month(value[2]), int(value[3]), int(value[4]), int(value[5]), int(value[6]), 0, time.FixedZone("IPP", offset))
	}
	if tag == ippTagDateTime {
		return ippInvalidValue{Tag: tag, Length: len(value)}
	}
	if tag == ippTagResolution && len(value) == 9 {
		unit := "dpi"
		if value[8] == 4 {
			unit = "dpcm"
		}
		return ippResolution{X: int(int32(binary.BigEndian.Uint32(value[:4]))), Y: int(int32(binary.BigEndian.Uint32(value[4:8]))), Unit: unit}
	}
	if tag == ippTagResolution {
		return ippInvalidValue{Tag: tag, Length: len(value)}
	}
	if tag == ippTagRange && len(value) == 8 {
		return ippRange{Min: int(int32(binary.BigEndian.Uint32(value[:4]))), Max: int(int32(binary.BigEndian.Uint32(value[4:8])))}
	}
	if tag == ippTagRange {
		return ippInvalidValue{Tag: tag, Length: len(value)}
	}
	if tag == ippTagCollection {
		return value
	}
	return string(value)
}

func stringValues(values []any) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if text, ok := value.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func firstString(values []any) string {
	if len(values) == 0 {
		return ""
	}
	text, _ := values[0].(string)
	return text
}

func firstTime(values []any) time.Time {
	if len(values) == 0 {
		return time.Time{}
	}
	t, _ := values[0].(time.Time)
	return t
}
