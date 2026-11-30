// Command geodata downloads Natural Earth and GeoNames data and writes the
// trimmed files that are embedded in the application.
package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	shapesURL    = "https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_50m_admin_0_countries.geojson"
	citiesURL    = "https://download.geonames.org/export/dump/cities1000.zip"
	countriesURL = "https://download.geonames.org/export/dump/countryInfo.txt"
	outDir       = "internal/geo/data/"
	maxDownload  = 64 << 20
)

// Natural Earth shapes without an ISO code, mapped to the country that
// contains them. Shapes that are not listed stay unclickable.
var codeOverrides = map[string]string{"SOL": "SO", "CYN": "CY"}

// country matches the JSON read by package geo. It is declared here because
// that package cannot compile until this command has written its files.
type country struct {
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	Continent string  `json:"continent"`
	Lat       float64 `json:"lat"`
	Lng       float64 `json:"lng"`
	HasPoint  bool    `json:"has_point"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "geodata:", err)
		os.Exit(1)
	}
}

func run() error {
	shapesRaw, err := download(shapesURL)
	if err != nil {
		return err
	}
	citiesZip, err := download(citiesURL)
	if err != nil {
		return err
	}
	countriesRaw, err := download(countriesURL)
	if err != nil {
		return err
	}

	countries := parseCountries(countriesRaw)
	cities, capitals, err := parseCities(citiesZip, countries)
	if err != nil {
		return err
	}
	shapes, err := trimShapes(shapesRaw, countries)
	if err != nil {
		return err
	}

	// Countries without a shape are located at their capital.
	list := make([]country, 0, len(countries))
	for code, c := range countries {
		if p, ok := capitals[code]; ok && !c.HasPoint {
			c.Lat, c.Lng, c.HasPoint = p[0], p[1], true
		}
		list = append(list, *c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Code < list[j].Code })

	countriesJSON, err := json.MarshalIndent(list, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(outDir+"countries.json", countriesJSON, 0o644); err != nil {
		return err
	}
	if err := writeGzip(outDir+"cities.tsv.gz", cities); err != nil {
		return err
	}
	if err := writeGzip(outDir+"shapes.geojson.gz", shapes); err != nil {
		return err
	}
	fmt.Printf("wrote %d countries, %d cities\n", len(list), bytes.Count(cities, []byte("\n")))
	return nil
}

func download(url string) ([]byte, error) {
	client := &http.Client{Timeout: 2 * time.Minute}
	res, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxDownload+1))
	if err == nil && len(b) > maxDownload {
		err = fmt.Errorf("%s: larger than %d bytes", url, maxDownload)
	}
	return b, err
}

func parseCountries(raw []byte) map[string]*country {
	out := map[string]*country{}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Split(line, "\t")
		if strings.HasPrefix(line, "#") || len(f) < 9 || len(f[0]) != 2 {
			continue
		}
		// AN and CS no longer exist but are still listed by GeoNames.
		if f[0] == "AN" || f[0] == "CS" {
			continue
		}
		out[f[0]] = &country{Code: f[0], Name: f[4], Continent: f[8]}
	}
	return out
}

func parseCities(zipped []byte, countries map[string]*country) ([]byte, map[string][2]float64, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		return nil, nil, err
	}
	f, err := zr.Open("cities1000.txt")
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	var rows [][]string
	largest := map[string]int{} // population by country code and name
	capitals := map[string][2]float64{}
	limited := &io.LimitedReader{R: f, N: maxDownload + 1}
	sc := bufio.NewScanner(limited)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		c := strings.Split(sc.Text(), "\t")
		if len(c) < 15 || countries[c[8]] == nil {
			continue
		}
		// Skip sections of cities and places that no longer exist.
		switch c[7] {
		case "PPLX", "PPLH", "PPLQ", "PPLW":
			continue
		}
		lat, err1 := strconv.ParseFloat(c[4], 64)
		lng, err2 := strconv.ParseFloat(c[5], 64)
		pop, err3 := strconv.Atoi(c[14])
		if err1 != nil || err2 != nil || err3 != nil {
			return nil, nil, fmt.Errorf("bad city row %q", c[0])
		}
		if c[7] == "PPLC" {
			capitals[c[8]] = [2]float64{lat, lng}
		}
		key := c[8] + "\t" + c[1]
		largest[key] = max(largest[key], pop)
		rows = append(rows, c)
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	if limited.N == 0 {
		return nil, nil, fmt.Errorf("cities: larger than %d bytes", maxDownload)
	}

	var out bytes.Buffer
	for _, c := range rows {
		pop, _ := strconv.Atoi(c[14]) // checked above
		if isDistrict(c[1], c[8], pop, largest) {
			continue
		}
		// Other names are kept for large cities only, e.g. "Cologne" for Köln.
		var alts []string
		if pop >= 100_000 {
			for _, a := range strings.Split(c[3], ",") {
				if len(a) > 3 && isASCII(a) {
					alts = append(alts, strings.ToLower(a))
				}
			}
		}
		fmt.Fprintf(&out, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
			c[0], c[1], c[2], c[8], c[4], c[5], pop, strings.Join(alts, ","))
	}
	return out.Bytes(), capitals, nil
}

// numbered matches names such as "Marseille 08" and "Paris 15 Vaugirard".
var numbered = regexp.MustCompile(`^(.+?) \d{1,2}(?: .*)?$`)

// isDistrict reports names that are clearly a part of a city although GeoNames
// does not code them as one (PPLX): a Japanese ward, or a larger city's name
// followed by a number. Other districts cannot be told apart from towns.
func isDistrict(name, country string, pop int, largest map[string]int) bool {
	if country == "JP" && strings.HasSuffix(name, "-ku") {
		return true
	}
	m := numbered.FindStringSubmatch(name)
	return m != nil && largest[country+"\t"+m[1]] > pop
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

type feature struct {
	Type       string         `json:"type"`
	Properties map[string]any `json:"properties"`
	Geometry   struct {
		Type        string `json:"type"`
		Coordinates any    `json:"coordinates"`
	} `json:"geometry"`
}

func trimShapes(raw []byte, countries map[string]*country) ([]byte, error) {
	var fc struct {
		Type     string    `json:"type"`
		Features []feature `json:"features"`
	}
	if err := json.Unmarshal(raw, &fc); err != nil {
		return nil, err
	}
	labelPop := map[string]float64{}
	for i := range fc.Features {
		f := &fc.Features[i]
		str := func(k string) string { s, _ := f.Properties[k].(string); return s }
		code := str("ISO_A2_EH")
		if countries[code] == nil {
			code = codeOverrides[str("ADM0_A3")]
		}
		// Where shapes share a code, the most populous one gives the label point.
		if c := countries[code]; c != nil {
			x, okX := f.Properties["LABEL_X"].(float64)
			y, okY := f.Properties["LABEL_Y"].(float64)
			pop, _ := f.Properties["POP_EST"].(float64)
			if okX && okY && (!c.HasPoint || pop > labelPop[code]) {
				c.Lat, c.Lng, c.HasPoint = y, x, true
				labelPop[code] = pop
			}
		}
		name := str("ADMIN")
		if c := countries[code]; c != nil {
			name = c.Name
		}
		f.Properties = map[string]any{"code": code, "name": name}
		f.Geometry.Coordinates = round(f.Geometry.Coordinates)
	}
	return json.Marshal(fc)
}

// round limits coordinates to three decimals, about 100 metres.
func round(v any) any {
	switch x := v.(type) {
	case float64:
		return math.Round(x*1000) / 1000
	case []any:
		for i := range x {
			x[i] = round(x[i])
		}
	}
	return v
}

func writeGzip(path string, data []byte) error {
	var buf bytes.Buffer
	w, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}
