package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestParseCitiesSkipsDistricts(t *testing.T) {
	var txt strings.Builder
	for i, c := range []struct {
		name, code, country string
		pop                 int
	}{
		{"Rovinj", "PPLA2", "HR", 11629},
		{"Paris 15 Vaugirard", "PPL", "FR", 229713}, // listed before its city
		{"Paris", "PPLC", "FR", 2138551},
		{"Marseille", "PPLA", "FR", 877215},
		{"Marseille 08", "PPLA5", "FR", 78837},
		{"Kamigyō-ku", "PPLA3", "JP", 83000},
		{"Trastevere", "PPLX", "IT", 5000},
		{"Mile 91", "PPL", "SL", 15491}, // no city called "Mile"
	} {
		f := make([]string, 19)
		f[0], f[1], f[2] = fmt.Sprint(i+1), c.name, c.name
		f[4], f[5], f[7], f[8], f[14] = "1", "2", c.code, c.country, fmt.Sprint(c.pop)
		txt.WriteString(strings.Join(f, "\t") + "\n")
	}
	var zipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	w, err := zw.Create("cities1000.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(txt.String())); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	countries := map[string]*country{"HR": {}, "FR": {}, "JP": {}, "IT": {}, "SL": {}}
	out, capitals, err := parseCities(zipped.Bytes(), countries)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		names = append(names, strings.Split(line, "\t")[1])
	}
	if got, want := strings.Join(names, ","), "Rovinj,Paris,Marseille,Mile 91"; got != want {
		t.Errorf("kept %q, want %q", got, want)
	}
	if _, ok := capitals["FR"]; !ok {
		t.Error("no capital for FR")
	}
}
