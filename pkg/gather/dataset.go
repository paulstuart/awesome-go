package gather

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
)

// urlColumn is the metrics.tsv key, matching a project's url in projects.jsonl.
const urlColumn = "url"

// metricFields maps each metrics.tsv column to its EnrichedProject field, and
// metricColumns lists those columns in struct order.
var metricFields, metricColumns = func() (map[string]int, []string) {
	fields := make(map[string]int)
	var columns []string
	t := reflect.TypeFor[EnrichedProject]()
	for i := range t.NumField() {
		if name, ok := t.Field(i).Tag.Lookup("tsv"); ok {
			fields[name] = i
			columns = append(columns, name)
		}
	}
	return fields, columns
}()

// WriteDataset stores projects as JSON Lines at catalogPath and their metrics as
// tab-separated values, keyed by URL, at metricsPath. Both hold one project per
// line in the given order, which keeps diffs small and merges easy.
func WriteDataset(catalogPath, metricsPath string, projects []EnrichedProject) error {
	err := writeFile(catalogPath, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		for _, p := range projects {
			if err := enc.Encode(p); err != nil {
				return fmt.Errorf("encode %s: %w", p.URL, err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	return writeFile(metricsPath, func(w io.Writer) error {
		tsv := csv.NewWriter(w)
		tsv.Comma = '\t'
		if err := tsv.Write(append([]string{urlColumn}, metricColumns...)); err != nil {
			return err
		}
		for _, p := range projects {
			record := []string{p.URL}
			v := reflect.ValueOf(p)
			for _, name := range metricColumns {
				record = append(record, formatValue(v.Field(metricFields[name])))
			}
			if err := tsv.Write(record); err != nil {
				return fmt.Errorf("write %s: %w", p.URL, err)
			}
		}
		tsv.Flush()
		return tsv.Error()
	})
}

func writeFile(path string, write func(io.Writer) error) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := write(f); err != nil {
		f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	return f.Close()
}

// ReadDataset loads a dataset written by WriteDataset. Metrics columns may be in
// any order, but every project must have a metrics row: a gap means the two
// files come from different runs.
func ReadDataset(catalogPath, metricsPath string) ([]EnrichedProject, error) {
	projects, err := readCatalog(catalogPath)
	if err != nil {
		return nil, err
	}
	header, rows, err := readMetrics(metricsPath)
	if err != nil {
		return nil, err
	}

	for i := range projects {
		p := &projects[i]
		record, ok := rows[p.URL]
		if !ok {
			return nil, fmt.Errorf("%s has no metrics for %s", metricsPath, p.URL)
		}
		v := reflect.ValueOf(p).Elem()
		for col, name := range header {
			if name == urlColumn {
				continue
			}
			if err := parseValue(v.Field(metricFields[name]), record[col]); err != nil {
				return nil, fmt.Errorf("%s: %s of %s: %w", metricsPath, name, p.URL, err)
			}
		}
	}
	return projects, nil
}

func readCatalog(path string) ([]EnrichedProject, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var projects []EnrichedProject
	dec := json.NewDecoder(f)
	for {
		var p EnrichedProject
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			return projects, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decode %s record %d: %w", path, len(projects)+1, err)
		}
		projects = append(projects, p)
	}
}

// readMetrics returns the column names and the records keyed by URL.
func readMetrics(path string) (header []string, rows map[string][]string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	tsv := csv.NewReader(f)
	tsv.Comma = '\t'
	records, err := tsv.ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(records) == 0 {
		return nil, nil, fmt.Errorf("%s is empty", path)
	}

	header = records[0]
	key := -1
	for i, name := range header {
		if name == urlColumn {
			key = i
		} else if _, ok := metricFields[name]; !ok {
			return nil, nil, fmt.Errorf("%s: unknown column %q", path, name)
		}
	}
	if key < 0 {
		return nil, nil, fmt.Errorf("%s: no %s column", path, urlColumn)
	}

	rows = make(map[string][]string, len(records)-1)
	for _, r := range records[1:] {
		rows[r[key]] = r
	}
	return header, rows, nil
}

func formatValue(v reflect.Value) string {
	if v.Kind() == reflect.Float64 {
		return strconv.FormatFloat(v.Float(), 'f', -1, 64)
	}
	return fmt.Sprint(v.Interface())
}

func parseValue(v reflect.Value, s string) error {
	switch v.Kind() {
	case reflect.String:
		v.SetString(s)
	case reflect.Bool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		v.SetBool(b)
	case reflect.Int:
		n, err := strconv.ParseInt(s, 10, 0)
		if err != nil {
			return err
		}
		v.SetInt(n)
	case reflect.Float64:
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		v.SetFloat(n)
	default:
		return fmt.Errorf("unsupported type %s", v.Type())
	}
	return nil
}
