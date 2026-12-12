// wx/metarshort.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Short forms of the report times and raw text
//
// A report's time, its valid time (ValidMETAR), is stored as the minutes
// since the previous report's.
//
// Much of a report's raw text repeats its other fields: the station, the
// wind, the temperature and dewpoint, the altimeter, the remarks' T group
// and the ddhhmmZ group. Each of those groups is stored as the one control
// byte that names it and rebuilt from the fields when decoding. The raw
// texts are joined by newlines, unless one of them has a newline. A raw text
// that would not come back exactly is stored as is, after a NUL byte.
//
// The station group is rebuilt from the ICAO code the airport is decoded
// with, so an airport must be decoded under the code it was compressed with.

// shorten replaces the report times and raw text with their short forms.
// The reports must have their valid times.
func (soa *METARSOA) shorten(icao string) {
	var minutes [][]byte
	var raws []string
	prev := time.Unix(0, 0).UTC()
	for m := range soa.records(icao) {
		minutes = append(minutes, []byte(strconv.FormatInt(int64(m.Time.Sub(prev)/time.Minute), 10)))
		raws = append(raws, shortenRaw(m))
		prev = m.Time
	}

	soa.ReportTime = minutes
	soa.Raw = raws
	if !slices.ContainsFunc(raws, func(r string) bool { return strings.Contains(r, "\n") }) {
		soa.Raw = []string{strings.Join(raws, "\n")}
	}
	soa.short = true
}

func shortenRaw(m METAR) string {
	groups := rawGroups(m)
	tokens := strings.Split(m.Raw, " ")
	for i, tok := range tokens {
		if g := slices.Index(groups, tok); g > 0 {
			tokens[i] = string(rune(g))
		}
	}
	short := strings.Join(tokens, " ")
	if expandRaw(short, m) != m.Raw {
		return "\x00" + m.Raw
	}
	return short
}

// withRaw returns m with its raw text rebuilt if soa holds the short form.
func (soa METARSOA) withRaw(m METAR) METAR {
	if soa.short {
		m.Raw = expandRaw(m.Raw, m)
	}
	return m
}

// expandRaw returns the raw text that shortenRaw shortened to short, given
// the report's other fields.
func expandRaw(short string, m METAR) string {
	if raw, ok := strings.CutPrefix(short, "\x00"); ok {
		return raw
	}
	groups := rawGroups(m)
	tokens := strings.Split(short, " ")
	for i, tok := range tokens {
		if len(tok) == 1 && tok[0] > 0 && int(tok[0]) < len(groups) {
			tokens[i] = groups[tok[0]]
		}
	}
	return strings.Join(tokens, " ")
}

// rawGroups returns the groups of m's raw text that its other fields give,
// indexed by the byte that stands for each.
func rawGroups(m METAR) []string {
	return []string{
		1: m.ICAO,
		2: windGroup(m),
		3: wholeDegrees(m.Temperature.Celsius()) + "/" + wholeDegrees(m.Dewpoint.Celsius()),
		4: fmt.Sprintf("A%04d", int(math.Round(float64(tenths(m.Altimeter))/3.38639))),
		5: "T" + tenthsDegrees(m.Temperature.Celsius()) + tenthsDegrees(m.Dewpoint.Celsius()),
		6: m.Time.UTC().Format("021504Z"),
	}
}

func windGroup(m METAR) string {
	dir := "VRB"
	if m.WindDir != nil {
		dir = fmt.Sprintf("%03d", *m.WindDir)
	}
	gust := ""
	if m.WindGust != nil && *m.WindGust > 0 {
		gust = fmt.Sprintf("G%02d", *m.WindGust)
	}
	return fmt.Sprintf("%s%02d%sKT", dir, m.WindSpeed, gust)
}

func tenths(v float32) int {
	return int(math.Round(float64(v) * 10))
}

// wholeDegrees writes a temperature as the temperature group does.
func wholeDegrees(c float32) string {
	w := int(math.Round(float64(tenths(c)) / 10))
	if c < 0 {
		return fmt.Sprintf("M%02d", -w)
	}
	return fmt.Sprintf("%02d", w)
}

// tenthsDegrees writes a temperature as the T group does.
func tenthsDegrees(c float32) string {
	t := tenths(c)
	if t < 0 {
		return fmt.Sprintf("1%03d", -t)
	}
	return fmt.Sprintf("0%03d", t)
}
