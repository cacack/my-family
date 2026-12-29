package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	gedcomlib "github.com/cacack/gedcom-go/v3/gedcom"
)

// DateQualifier represents the precision qualifier for a genealogical date.
type DateQualifier string

const (
	DateExact DateQualifier = "exact" // No qualifier, precise date
	DateAbout DateQualifier = "abt"   // About/approximately (ABT)
	DateCalc  DateQualifier = "cal"   // Calculated (CAL)
	DateEst   DateQualifier = "est"   // Estimated (EST)
	DateBef   DateQualifier = "bef"   // Before (BEF)
	DateAft   DateQualifier = "aft"   // After (AFT)
	DateBet   DateQualifier = "bet"   // Between (BET ... AND ...)
	DateFrom  DateQualifier = "from"  // From/to range (FROM ... TO ...)
	DateInt   DateQualifier = "int"   // Interpreted (INT <date> (<original phrase>))
	DateTo    DateQualifier = "to"    // Period end with no start (TO <date>)
)

// AllDateQualifiers returns every valid DateQualifier value.
func AllDateQualifiers() []DateQualifier {
	return []DateQualifier{DateExact, DateAbout, DateCalc, DateEst, DateBef, DateAft, DateBet, DateFrom, DateInt, DateTo}
}

// IsValid reports whether the value is one of AllDateQualifiers.
func (d DateQualifier) IsValid() bool {
	return slices.Contains(AllDateQualifiers(), d)
}

// GenDate represents a genealogical date with flexible precision per GEDCOM 5.5 spec.
type GenDate struct {
	Raw       string        `json:"raw"`                // Original input string
	Qualifier DateQualifier `json:"qualifier"`          // Date qualifier
	Year      *int          `json:"year,omitempty"`     // Year (nil if unknown)
	Month     *int          `json:"month,omitempty"`    // Month 1-12 (nil if unknown)
	Day       *int          `json:"day,omitempty"`      // Day 1-31 (nil if unknown)
	Year2     *int          `json:"year2,omitempty"`    // End year for ranges
	Month2    *int          `json:"month2,omitempty"`   // End month for ranges
	Day2      *int          `json:"day2,omitempty"`     // End day for ranges
	Calendar  string        `json:"calendar,omitempty"` // DGREGORIAN (default), DJULIAN, etc.
	// Calendar2 is a range end's calendar when the end carries its own escape
	// naming a different calendar ("BET @#DJULIAN@ 1700 AND @#DGREGORIAN@
	// 1710"); empty means the end is in Calendar.
	Calendar2 string `json:"calendar2,omitempty"`

	// InterpretedFrom holds the original phrase a date was read from, e.g.
	// "about eighteen fifty" from the interpreted date "INT 1850 (about
	// eighteen fifty)", or "Est. 1890-1950" from "BET 1890 AND 1950 (Est.
	// 1890-1950)", a GEDCOM 7.0 PHRASE beside any other date form (#1978).
	// Preserved for research transparency so others can evaluate the interpretation.
	InterpretedFrom string `json:"interpreted_from,omitempty"`
}

// Calendar identifiers stored in GenDate.Calendar. These match the token inside
// a GEDCOM calendar escape sequence (e.g. "@#DJULIAN@" -> "DJULIAN").
const (
	CalendarGregorian = "DGREGORIAN" // Default, modern calendar
	CalendarJulian    = "DJULIAN"    // Julian calendar (pre-1752 English records)
	CalendarHebrew    = "DHEBREW"    // Hebrew calendar (Jewish records)
	CalendarFrench    = "DFRENCH R"  // French Republican calendar (1792-1805)
)

// calendarTokens is the set of recognized calendar escape tokens.
var calendarTokens = map[string]bool{
	CalendarGregorian: true,
	CalendarJulian:    true,
	CalendarHebrew:    true,
	CalendarFrench:    true,
}

// GEDCOM month abbreviations (Gregorian and Julian share these).
var monthMap = map[string]int{
	"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6,
	"JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12,
}

var reverseMonthMap = map[int]string{
	1: "JAN", 2: "FEB", 3: "MAR", 4: "APR", 5: "MAY", 6: "JUN",
	7: "JUL", 8: "AUG", 9: "SEP", 10: "OCT", 11: "NOV", 12: "DEC",
}

// hebrewMonthMap maps Hebrew month codes to month numbers (GEDCOM numbering,
// Tishrei=1). Adar II (ADS=7) only exists in leap years.
var hebrewMonthMap = map[string]int{
	"TSH": 1, "CSH": 2, "KSL": 3, "TVT": 4, "SHV": 5, "ADR": 6, "ADS": 7,
	"NSN": 8, "IYR": 9, "SVN": 10, "TMZ": 11, "AAV": 12, "ELL": 13,
}

var reverseHebrewMonthMap = reverseMonthCodes(hebrewMonthMap)

// frenchMonthMap maps French Republican month codes to month numbers. Month 13
// (COMP) is the complementary days (Sans-culottides).
//
//nolint:misspell // THER is the GEDCOM code for Thermidor, not "there"
var frenchMonthMap = map[string]int{
	"VEND": 1, "BRUM": 2, "FRIM": 3, "NIVO": 4, "PLUV": 5, "VENT": 6, "GERM": 7,
	"FLOR": 8, "PRAI": 9, "MESS": 10, "THER": 11, "FRUC": 12, "COMP": 13,
}

var reverseFrenchMonthMap = reverseMonthCodes(frenchMonthMap)

// reverseMonthCodes inverts a month-code map for formatting.
func reverseMonthCodes(m map[string]int) map[int]string {
	r := make(map[int]string, len(m))
	for code, num := range m {
		r[num] = code
	}
	return r
}

// monthMapFor returns the month-code lookup table for the given calendar.
func monthMapFor(calendar string) map[string]int {
	switch calendar {
	case CalendarHebrew:
		return hebrewMonthMap
	case CalendarFrench:
		return frenchMonthMap
	default: // Gregorian and Julian
		return monthMap
	}
}

// reverseMonthMapFor returns the month-number to code table for the given calendar.
func reverseMonthMapFor(calendar string) map[int]string {
	switch calendar {
	case CalendarHebrew:
		return reverseHebrewMonthMap
	case CalendarFrench:
		return reverseFrenchMonthMap
	default: // Gregorian and Julian
		return reverseMonthMap
	}
}

// maxMonthFor returns the highest valid month number for the given calendar.
// Hebrew and French Republican calendars have a 13th month.
func maxMonthFor(calendar string) int {
	if calendar == CalendarHebrew || calendar == CalendarFrench {
		return 13
	}
	return 12
}

// qualifierPrefixes maps GEDCOM date prefixes to their qualifiers.
var qualifierPrefixes = []struct {
	prefix    string
	qualifier DateQualifier
}{
	{"ABT ", DateAbout},
	{"ABOUT ", DateAbout},
	{"CAL ", DateCalc},
	{"EST ", DateEst},
	{"BEF ", DateBef},
	{"BEFORE ", DateBef},
	{"AFT ", DateAft},
	{"AFTER ", DateAft},
	{"BET ", DateBet},
	{"FROM ", DateFrom},
	{"TO ", DateTo},
}

// ParseGenDate parses a GEDCOM-format date string into a GenDate. It detects and
// strips a leading calendar escape sequence (e.g. "@#DJULIAN@") into Calendar,
// interpreting month codes according to that calendar; unrecognized escapes are
// left in place and the date is treated as Gregorian. A BET/FROM range's end
// date may carry its own escape, recorded in Calendar2.
//
// A dual year ("1750/51") is read as its later year (1751), and a BC year as a
// negative year ("44 BC" is -44), so both sort sensibly in memory (Before,
// After) and in the read model's sort columns. Raw keeps the text as written
// for display and GEDCOM export.
//
// A trailing "(<phrase>)" after a date that is not INT ("BET 1890 AND 1950
// (Est. 1890-1950)") is the phrase the date was read from, kept in
// InterpretedFrom with its casing (#1978); a date that is only "(<phrase>)"
// is a date phrase with no parsed parts.
func ParseGenDate(s string) GenDate {
	s = strings.TrimSpace(s)
	if s == "" {
		return GenDate{}
	}

	gd := GenDate{
		Raw:       s,
		Qualifier: DateExact,
		Calendar:  CalendarGregorian,
	}

	if !strings.HasPrefix(strings.ToUpper(s), "INT ") {
		if date, phrase, ok := strings.Cut(s, "("); ok && date != "" && strings.HasSuffix(phrase, ")") {
			s = strings.TrimSpace(date)
			gd.InterpretedFrom = strings.TrimSuffix(phrase, ")")
		}
	}

	work := strings.ToUpper(s)

	// Extract the (start) date's calendar escape (e.g. "@#DJULIAN@") if present.
	// It may appear before or after a qualifier, so we strip it first. A range
	// end may carry its own escape, so only the text before it is searched.
	head, tail := splitAtRangeEnd(work)
	if cal, rest, ok := extractCalendarEscape(head); ok {
		gd.Calendar = cal
		work = rest + tail
	}

	// Handle interpreted dates (INT <date> (<original phrase>)) before the other
	// qualifiers, since the parenthetical phrase must keep its original casing.
	if strings.HasPrefix(work, "INT ") {
		return parseInterpretedGenDate(s, gd)
	}

	// Check for qualifiers using table-driven lookup
	for _, qp := range qualifierPrefixes {
		if strings.HasPrefix(work, qp.prefix) {
			gd.Qualifier = qp.qualifier
			work = strings.TrimPrefix(work, qp.prefix)
			break
		}
	}

	// Handle ranges (BET ... AND ..., FROM ... TO ...)
	if gd.Qualifier == DateBet {
		if parts := strings.SplitN(work, " AND ", 2); len(parts) == 2 {
			parseSimpleDate(strings.TrimSpace(parts[0]), gd.Calendar, &gd.Year, &gd.Month, &gd.Day)
			gd.parseRangeEnd(parts[1])
			return gd
		}
	}
	if gd.Qualifier == DateFrom {
		if parts := strings.SplitN(work, " TO ", 2); len(parts) == 2 {
			parseSimpleDate(strings.TrimSpace(parts[0]), gd.Calendar, &gd.Year, &gd.Month, &gd.Day)
			gd.parseRangeEnd(parts[1])
			return gd
		}
	}

	// Parse simple date
	parseSimpleDate(work, gd.Calendar, &gd.Year, &gd.Month, &gd.Day)
	return gd
}

// splitAtRangeEnd splits an upper-cased date at its first range connector
// (" AND " or " TO "), so head is the start date and tail, which keeps the
// connector, is the rest. A date with no connector is all head.
func splitAtRangeEnd(s string) (head, tail string) {
	i := len(s)
	for _, sep := range []string{" AND ", " TO "} {
		if j := strings.Index(s, sep); j != -1 && j < i {
			i = j
		}
	}
	return s[:i], s[i:]
}

// parseRangeEnd parses a BET/FROM range's end date into Year2/Month2/Day2. The
// end is in the start's calendar unless it carries its own calendar escape
// (GEDCOM allows one per date), which is then recorded in Calendar2 when it
// differs from Calendar.
func (g *GenDate) parseRangeEnd(s string) {
	s = strings.TrimSpace(s)
	if cal, rest, ok := extractCalendarEscape(s); ok {
		s = rest
		if cal != g.Calendar {
			g.Calendar2 = cal
		}
	}
	parseSimpleDate(s, g.endCalendar(), &g.Year2, &g.Month2, &g.Day2)
}

// UnmarshalJSON decodes a stored GenDate. Before Calendar2 existed (#1227), a
// range whose end carries its own calendar escape ("BET 1740 AND @#DHEBREW@
// 5500") was stored with the end's calendar as Calendar and no end date, so
// such a date stored without Calendar2 is re-read from Raw. Events stay as
// written; replaying them projects the corrected date (#1239). An INT date is
// re-read too (#1906), as is one stored with no year in another calendar
// (#622). Any other date decodes as stored.
func (g *GenDate) UnmarshalJSON(data []byte) error {
	type stored GenDate // no methods, so decoding it doesn't recurse
	var s stored
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	*g = GenDate(s)
	if g.Calendar2 == "" {
		if _, tail := splitAtRangeEnd(strings.ToUpper(g.Raw)); strings.Contains(tail, "@#") {
			*g = ParseGenDate(g.Raw)
			return nil
		}
	}
	// Before #1906 an INT date with a calendar escape was stored with no year,
	// and one whose phrase quotes an escape took the phrase's calendar.
	if g.Qualifier == DateInt && g.Raw != "" {
		*g = ParseGenDate(g.Raw)
		return nil
	}
	// A GEDCOM 7.0 calendar keyword ("JULIAN 14 FEB 1689") was not read
	// before #622: such a date was stored as Gregorian with no year.
	if g.Year == nil {
		if parsed := ParseGenDate(g.Raw); parsed.Calendar != g.Calendar {
			*g = parsed
		}
	}
	return nil
}

// endCalendar returns the calendar of a range's end date: Calendar2 when the
// end carries its own calendar, otherwise Calendar.
func (g *GenDate) endCalendar() string {
	if g.Calendar2 != "" {
		return g.Calendar2
	}
	return g.Calendar
}

// DateInputError is a date rejected by NormalizeDateInput. Unreadable is true
// when the text can't be stored as a dated value at all (it isn't a GEDCOM
// date, or uses a form stored without a year), so keeping it as a date phrase
// is the way to save it; it is false for a real-looking date that doesn't
// exist in the calendar, such as "31 FEB 1900".
type DateInputError struct {
	Reason     string
	Unreadable bool
}

func (e *DateInputError) Error() string { return e.Reason }

// NormalizeDateInput converts a date as a person typed it to the GEDCOM form
// it is stored in, then checks it with validateDate. Unambiguous English
// is converted (see englishDateToGEDCOM), so "about Sept 1850" is stored as
// "ABT SEP 1850"; anything else is checked as typed and returned unchanged.
// A rejection quotes the date as it was typed.
func NormalizeDateInput(s string) (string, error) {
	converted, ok := englishDateToGEDCOM(s)
	if !ok {
		converted = s
	}
	if err := validateDate(converted, s); err != nil {
		return "", err
	}
	return converted, nil
}

// englishLeadingWords are the words that may start a typed date, with their
// GEDCOM keyword. GEDCOM's own keywords are included so a date mixing the
// two ("bef. 5 March 1850") still converts.
var englishLeadingWords = map[string]string{
	"about": "ABT", "abt": "ABT", "circa": "ABT", "c": "ABT", "ca": "ABT",
	"before": "BEF", "bef": "BEF",
	"after": "AFT", "aft": "AFT",
	"between": "BET", "bet": "BET",
	"from": "FROM", "to": "TO",
	"est": "EST", "cal": "CAL",
}

// englishDateWords are the words that may appear anywhere in a typed date:
// range connectors, BC era markers (with or without periods; the trailing
// one is already trimmed) and English month names, full or abbreviated.
var englishDateWords = func() map[string]string {
	words := map[string]string{
		"and": "AND", "to": "TO", "sept": "SEP",
		"bc": "BC", "b.c": "BC", "bce": "BCE", "b.c.e": "BCE",
	}
	for m := time.January; m <= time.December; m++ {
		name := strings.ToLower(m.String())
		words[name] = reverseMonthMap[int(m)]
		words[name[:3]] = reverseMonthMap[int(m)]
	}
	return words
}()

// englishDateToGEDCOM rewrites a date typed in plain English, such as
// "circa 1850", "before 5 Sept 1900" or "between 1840 and 1850", into GEDCOM
// form. It only rewrites words; gedcom-go still parses and validates the
// result. It reports false, changing nothing, unless every word is a known
// qualifier, connector, era marker or month (a trailing "." is ignored) or a
// number, so text with any doubt about its meaning is left for validation to
// reject. An AD marker ("500 AD", "500 A.D.") right after a year is dropped,
// since a GEDCOM year is AD unless marked BC. Date phrases, interpreted dates
// and calendar escapes are never rewritten.
func englishDateToGEDCOM(s string) (string, bool) {
	if strings.ContainsAny(s, "(@") {
		return "", false
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return "", false
	}
	out := make([]string, 0, len(fields))
	for i, field := range fields {
		word := strings.TrimSuffix(strings.ToLower(field), ".")
		if gedcom, ok := englishLeadingWords[word]; ok && i == 0 {
			out = append(out, gedcom)
		} else if gedcom, ok := englishDateWords[word]; ok {
			out = append(out, gedcom)
		} else if isNumeral(word) {
			out = append(out, word)
		} else if (word == "ad" || word == "a.d") && len(out) > 0 && isNumeral(out[len(out)-1]) && !isBCWordAt(fields, i+1) {
			continue
		} else {
			return "", false
		}
	}
	return strings.Join(out, " "), true
}

// isBCWordAt reports whether fields[i] is a BC era marker, so an AD marker
// before it ("500 AD BC") contradicts it instead of being dropped.
func isBCWordAt(fields []string, i int) bool {
	if i >= len(fields) {
		return false
	}
	gedcom := englishDateWords[strings.TrimSuffix(strings.ToLower(fields[i]), ".")]
	return gedcom == "BC" || gedcom == "BCE"
}

// isNumeral reports whether word is a day or year, including a dual year.
func isNumeral(word string) bool {
	return word != "" && strings.Trim(word, "0123456789/") == ""
}

// validateDate checks s, a date as it will be stored, quoting typed (the text
// the person entered, which s may be a GEDCOM rewrite of) in a rejection. It
// rejects text that isn't a GEDCOM date (e.g. "garbage", "1850-01-01",
// "31 FEB 19xx"), dates that don't exist in the calendar (e.g.
// "31 FEB 1900", "0 JAN 1850", year 0) and ranges that end before they start
// ("BET 1860 AND 1850"); a GEDCOM date phrase in parentheses, such as "(about the
// time of the war)", is always accepted. An empty string is valid: it means no
// date. A rejection is a *DateInputError.
//
// Accepted dates (other than phrases) always parse to a year with ParseGenDate.
// ParseGenDate stays lenient so imported and already-stored dates keep loading;
// this check is for new input only. Syntax and calendar rules come from
// gedcom-go, which currently checks day counts for Gregorian dates only.
func validateDate(s, typed string) error {
	s = strings.TrimSpace(s)
	typed = strings.TrimSpace(typed)
	if s == "" {
		return nil
	}
	gd := ParseGenDate(s)
	d, err := gedcomlib.ParseDate(s)
	if err != nil {
		// gedcom-go refuses a 0 day, month or year (since v3.7.0) with a
		// reason that names neither the date nor the fix, so those get ours.
		if reason := zeroComponentReason(s, gd); reason != "" {
			return &DateInputError{Reason: fmt.Sprintf("%q is not a real calendar date (%s)", typed, reason)}
		}
		return &DateInputError{
			Reason:     fmt.Sprintf("%q is not a recognized date; use a form like \"1 JAN 1850\", \"about 1850\" or \"between 1850 and 1860\", or keep it as text in parentheses as a date phrase", typed),
			Unreadable: true,
		}
	}
	// gedcom-go's Validate also refuses a reversed range (since v3.7.0); ours
	// says which endpoint is later.
	if gd.Year != nil && gd.isReversedRange() {
		start, end := rangeEndpointText(s)
		if gd.Calendar2 != "" {
			start = calendarName(gd.Calendar) + " " + start
			end = calendarName(gd.endCalendar()) + " " + end
		}
		return &DateInputError{Reason: fmt.Sprintf("%q is a reversed range: %s is after %s; put the earlier date first", typed, start, end)}
	}
	// Validate checks a range or period's end date too; drop gedcom-go's
	// "invalid end date: " and "invalid date: " prefixes so the reason reads
	// the same for either endpoint.
	if err := d.Validate(); err != nil {
		reason := strings.TrimPrefix(err.Error(), "invalid end date: ")
		reason = strings.TrimPrefix(reason, "invalid date: ")
		return &DateInputError{Reason: fmt.Sprintf("%q is not a real calendar date (%s)", typed, reason)}
	}
	if strings.HasPrefix(s, "(") {
		return nil
	}
	// Every accepted date must be stored with a year. ParseGenDate reads one
	// from every form gedcom-go accepts today; this guards against a form it
	// doesn't, such as one added by a gedcom-go upgrade.
	if gd.Year == nil {
		return &DateInputError{
			Reason:     fmt.Sprintf("%q is not a supported date yet; use a form like \"1 JAN 1850\" or \"about 1850\", or keep it as text in parentheses as a date phrase", typed),
			Unreadable: true,
		}
	}
	if reason := zeroComponentReason(s, gd); reason != "" {
		return &DateInputError{Reason: fmt.Sprintf("%q is not a real calendar date (%s)", typed, reason)}
	}
	return nil
}

// zeroComponentReason explains a 0 day, month or year in the date s, which
// ParseGenDate read as gd, or returns "" when it has none.
func zeroComponentReason(s string, gd GenDate) string {
	if gd.Year == nil {
		return ""
	}
	isZero := func(v *int) bool { return v != nil && *v == 0 }
	if isZero(gd.Day) || isZero(gd.Day2) || isZero(gd.Month) || isZero(gd.Month2) {
		if err := gd.Validate(); err != nil {
			return err.Error()
		}
	}
	if *gd.Year == 0 || isZero(gd.Year2) || hasDualYearFromZero(s) {
		return "there is no year 0: 1 BC is followed by 1 AD"
	}
	return ""
}

// hasDualYearFromZero reports whether s holds a dual year whose first year is
// 0 ("0/1"). ParseGenDate reads a dual year as its later year, so the year-0
// check on Year and Year2 alone misses it.
func hasDualYearFromZero(s string) bool {
	for _, field := range strings.Fields(s) {
		if first, _, dual := strings.Cut(field, "/"); dual && first != "" && strings.Trim(first, "0") == "" {
			return true
		}
	}
	return false
}

// rangeEndpointText returns the start and end of a BET/FROM range s as
// written, without its qualifier or calendar escapes, so a rejection quotes
// "1750/51" rather than the sort year 1751 it parses to.
func rangeEndpointText(s string) (start, end string) {
	work := strings.ToUpper(s)
	for {
		_, rest, ok := extractCalendarEscape(work)
		if !ok {
			break
		}
		work = rest
	}
	sep := " AND "
	if strings.HasPrefix(work, "FROM ") {
		sep = " TO "
	}
	work = strings.TrimPrefix(strings.TrimPrefix(work, "BET "), "FROM ")
	start, end, _ = strings.Cut(work, sep)
	return strings.TrimSpace(start), strings.TrimSpace(end)
}

// isReversedRange reports whether a BET/FROM range ends before it starts,
// comparing only the precision both endpoints share, so "BET JAN 1850 AND
// 1850" is not reversed. Endpoints in one calendar are compared as written,
// since its month numbers run in calendar order. Endpoints in different
// calendars ("BET @#DJULIAN@ 1700 AND @#DGREGORIAN@ 1690") don't share
// year or month boundaries, so the range is reversed only when the last day
// the end can mean is before the first day the start can mean; a range that
// can't be placed is not reported as reversed.
func (g *GenDate) isReversedRange() bool {
	if g.Year == nil || g.Year2 == nil {
		return false
	}
	if g.Calendar2 != "" {
		startEarliest, _, startOK := endpointBounds(g.Calendar, g.Year, g.Month, g.Day)
		_, endLatest, endOK := endpointBounds(g.endCalendar(), g.Year2, g.Month2, g.Day2)
		return startOK && endOK && endLatest < startEarliest
	}
	if *g.Year != *g.Year2 {
		return *g.Year > *g.Year2
	}
	if g.Month == nil || g.Month2 == nil {
		return false
	}
	if *g.Month != *g.Month2 {
		return *g.Month > *g.Month2
	}
	return g.Day != nil && g.Day2 != nil && *g.Day > *g.Day2
}

// parseInterpretedGenDate parses an interpreted date of the form
// "INT <date> (<original phrase>)". The date portion is parsed normally and the
// parenthetical phrase is preserved (with its original casing) in InterpretedFrom.
// The "INT " prefix has already been detected by the caller; s is the original
// (case-preserving) input and gd carries Raw/Calendar defaults.
func parseInterpretedGenDate(s string, gd GenDate) GenDate {
	gd.Qualifier = DateInt

	rest := strings.TrimSpace(s[len("INT "):])
	datePart := rest
	if start := strings.Index(rest, "("); start != -1 {
		datePart = strings.TrimSpace(rest[:start])
		phrase := rest[start+1:]
		if end := strings.LastIndex(phrase, ")"); end != -1 {
			phrase = phrase[:end]
		}
		gd.InterpretedFrom = phrase
	}

	// The calendar is the date's own; the phrase may quote another.
	datePart = strings.ToUpper(datePart)
	gd.Calendar = CalendarGregorian
	if cal, date, ok := extractCalendarEscape(datePart); ok {
		gd.Calendar, datePart = cal, date
	}

	parseSimpleDate(datePart, gd.Calendar, &gd.Year, &gd.Month, &gd.Day)
	return gd
}

// gedcom7Calendars maps a GEDCOM 7.0 calendar keyword ("JULIAN 14 FEB 1689")
// to the token of the 5.5.1 escape that names the same calendar.
var gedcom7Calendars = map[string]string{
	"GREGORIAN": CalendarGregorian,
	"JULIAN":    CalendarJulian,
	"HEBREW":    CalendarHebrew,
	"FRENCH_R":  CalendarFrench,
}

// extractCalendarEscape finds and removes a GEDCOM calendar escape sequence
// (e.g. "@#DJULIAN@") or, failing that, a GEDCOM 7.0 calendar keyword (e.g.
// "JULIAN") from an upper-cased date string. It returns the calendar token,
// the remaining string with whitespace normalized, and whether a known
// calendar was found. Unknown escapes are left in place and reported as not
// found. A keyword is only looked for before an INT date's "(" phrase.
func extractCalendarEscape(s string) (calendar, rest string, found bool) {
	start := strings.Index(s, "@#")
	if start == -1 {
		fields := strings.Fields(s)
		for i, field := range fields {
			if strings.HasPrefix(field, "(") {
				break
			}
			if token, ok := gedcom7Calendars[field]; ok {
				return token, strings.Join(append(fields[:i:i], fields[i+1:]...), " "), true
			}
		}
		return "", s, false
	}
	end := strings.Index(s[start+2:], "@")
	if end == -1 {
		return "", s, false
	}
	token := s[start+2 : start+2+end]
	if !calendarTokens[token] {
		return "", s, false
	}
	remainder := s[:start] + " " + s[start+2+end+1:]
	return token, strings.Join(strings.Fields(remainder), " "), true
}

// bcSuffixes are the era markers gedcom-go accepts after a BC year.
var bcSuffixes = map[string]bool{"BC": true, "B.C.": true, "BCE": true, "B.C.E.": true}

// parseSimpleDate parses a simple date like "1 JAN 1850", "JAN 1850", or "1850",
// optionally with a dual year ("1750/51") or a BC suffix ("44 BC").
// Month codes are interpreted according to the given calendar system.
func parseSimpleDate(s, calendar string, year, month, day **int) {
	s = strings.TrimSpace(s)
	parts := strings.Fields(s)
	months := monthMapFor(calendar)

	bc := false
	if n := len(parts); n > 1 && bcSuffixes[parts[n-1]] {
		bc = true
		parts = parts[:n-1]
	}
	setYear := func(text string) {
		if y, ok := parseYear(text, bc); ok {
			*year = &y
		}
	}

	switch len(parts) {
	case 1:
		// Year only: "1850"
		setYear(parts[0])
	case 2:
		// Month Year: "JAN 1850"
		if m, ok := months[parts[0]]; ok {
			*month = &m
			setYear(parts[1])
		}
	case 3:
		// Day Month Year: "1 JAN 1850"
		if d, err := strconv.Atoi(parts[0]); err == nil {
			*day = &d
		}
		if m, ok := months[parts[1]]; ok {
			*month = &m
		}
		setYear(parts[2])
	}
}

// parseYear reads a year field, negated when bc is set. A dual year
// ("1750/51", from the switch to a 1 January new year) names two consecutive
// years, so it reads as the later one; the second part is not parsed, which
// keeps "1699/00" (1700) from losing its century.
func parseYear(s string, bc bool) (int, bool) {
	first, _, dual := strings.Cut(s, "/")
	y, err := strconv.Atoi(first)
	if err != nil {
		return 0, false
	}
	if bc {
		y = -y
	}
	if dual {
		y++
	}
	return y, true
}

// String returns the GEDCOM-format string representation.
func (g *GenDate) String() string {
	if g.Raw != "" {
		return g.Raw
	}
	return g.Format()
}

// Format generates a GEDCOM-format date string from the parsed components,
// followed by " (<InterpretedFrom>)" when the date was read from a phrase.
func (g *GenDate) Format() string {
	if g.Year == nil {
		return ""
	}
	date := g.formatDate()
	if g.InterpretedFrom != "" {
		return fmt.Sprintf("%s (%s)", date, g.InterpretedFrom)
	}
	return date
}

// formatDate generates a GEDCOM-format date string from the parsed
// components other than InterpretedFrom.
func (g *GenDate) formatDate() string {

	// GEDCOM order is qualifier then calendar escape, e.g. "ABT @#DJULIAN@ 1600".
	var qualPrefix string
	switch g.Qualifier {
	case DateAbout:
		qualPrefix = "ABT "
	case DateCalc:
		qualPrefix = "CAL "
	case DateEst:
		qualPrefix = "EST "
	case DateBef:
		qualPrefix = "BEF "
	case DateTo:
		qualPrefix = "TO "
	case DateAft:
		qualPrefix = "AFT "
	case DateBet:
		return fmt.Sprintf("BET %s AND %s", g.calendarEscape()+formatSimpleDate(g.Calendar, g.Year, g.Month, g.Day), g.endCalendarEscape()+formatSimpleDate(g.endCalendar(), g.Year2, g.Month2, g.Day2))
	case DateFrom:
		if g.Year2 == nil {
			qualPrefix = "FROM "
			break
		}
		return fmt.Sprintf("FROM %s TO %s", g.calendarEscape()+formatSimpleDate(g.Calendar, g.Year, g.Month, g.Day), g.endCalendarEscape()+formatSimpleDate(g.endCalendar(), g.Year2, g.Month2, g.Day2))
	case DateInt:
		qualPrefix = "INT "
	}

	return qualPrefix + g.calendarEscape() + formatSimpleDate(g.Calendar, g.Year, g.Month, g.Day)
}

// endCalendarEscape returns the escape prefix (with trailing space) for a
// range end in its own calendar (Calendar2), Gregorian included, since an end
// with no escape is read in the start's calendar; otherwise it is empty.
func (g *GenDate) endCalendarEscape() string {
	if g.Calendar2 == "" {
		return ""
	}
	return "@#" + g.Calendar2 + "@ "
}

// calendarEscape returns the GEDCOM escape prefix (with trailing space) for a
// non-Gregorian calendar, or an empty string for Gregorian/unset calendars.
func (g *GenDate) calendarEscape() string {
	if g.Calendar == "" || g.Calendar == CalendarGregorian {
		return ""
	}
	return "@#" + g.Calendar + "@ "
}

func formatSimpleDate(calendar string, year, month, day *int) string {
	if year == nil {
		return ""
	}
	months := reverseMonthMapFor(calendar)
	var parts []string
	if day != nil {
		parts = append(parts, strconv.Itoa(*day))
	}
	if month != nil {
		if code, ok := months[*month]; ok {
			parts = append(parts, code)
		}
	}
	if *year < 0 {
		parts = append(parts, strconv.Itoa(-*year), "BC")
	} else {
		parts = append(parts, strconv.Itoa(*year))
	}
	return strings.Join(parts, " ")
}

// IsEmpty returns true if the date has no meaningful data.
func (g *GenDate) IsEmpty() bool {
	return g.Year == nil && g.Month == nil && g.Day == nil
}

// ToTime converts the GenDate to a time.Time for sorting purposes.
// Returns the earliest possible date based on the qualifier. A BC year is
// converted to Go's astronomical numbering, where 1 BC is year 0 ("44 BC" is
// -43), so durations across BC/AD come out exact.
func (g *GenDate) ToTime() time.Time {
	if g.Year == nil {
		return time.Time{}
	}
	// Historical (non-Gregorian) calendar dates cannot be placed on a Gregorian
	// timeline directly, so convert them first. A conversion failure (e.g. a
	// malformed date) sorts as unknown rather than at an arbitrary instant.
	if g.Calendar != "" && g.Calendar != CalendarGregorian {
		greg, err := g.ToGregorian()
		if err != nil {
			return time.Time{}
		}
		return greg.ToTime()
	}
	year := *g.Year
	if year < 0 {
		year++
	}
	month := time.January
	day := 1
	if g.Month != nil {
		month = time.Month(*g.Month)
	}
	if g.Day != nil {
		day = *g.Day
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// EarliestSortDate is the earliest sort date every read model can store:
// PostgreSQL's DATE begins at 24 NOV 4714 BC (proleptic Gregorian), which is
// year -4713 in Go's astronomical numbering.
var EarliestSortDate = time.Date(-4713, time.November, 24, 0, 0, 0, 0, time.UTC)

// SortDate returns the date stored in the read model's *_date_sort columns:
// ToTime, so a BC date keeps a negative year ("44 BC" is -43), except that a
// date earlier than EarliestSortDate is clamped to it so every backend can
// store it. The clamp is lossy; ToTime is the exact value.
func (g *GenDate) SortDate() time.Time {
	t := g.ToTime()
	if !t.IsZero() && t.Before(EarliestSortDate) {
		return EarliestSortDate
	}
	return t
}

// Validate checks if the date components are valid.
func (g *GenDate) Validate() error {
	maxMonth := maxMonthFor(g.Calendar)
	if g.Month != nil && (*g.Month < 1 || *g.Month > maxMonth) {
		return fmt.Errorf("month must be 1-%d, got %d", maxMonth, *g.Month)
	}
	if g.Day != nil && (*g.Day < 1 || *g.Day > 31) {
		return fmt.Errorf("day must be 1-31, got %d", *g.Day)
	}
	maxMonth2 := maxMonthFor(g.endCalendar())
	if g.Month2 != nil && (*g.Month2 < 1 || *g.Month2 > maxMonth2) {
		return fmt.Errorf("end month must be 1-%d, got %d", maxMonth2, *g.Month2)
	}
	if g.Day2 != nil && (*g.Day2 < 1 || *g.Day2 > 31) {
		return fmt.Errorf("end day must be 1-31, got %d", *g.Day2)
	}
	return nil
}

// Before returns true if this date is before the other date.
func (g *GenDate) Before(other *GenDate) bool {
	return g.ToTime().Before(other.ToTime())
}

// After returns true if this date is after the other date.
func (g *GenDate) After(other *GenDate) bool {
	return g.ToTime().After(other.ToTime())
}
