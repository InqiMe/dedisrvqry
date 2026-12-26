package offer

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var eurosPattern = regexp.MustCompile(`^([0-9]{1,12})(?:\.([0-9]+))?$`)

// Digits beyond the cents round half up, so "0.0671" becomes 7 cents. The arithmetic is integer, so no float error
// enters a price.
func ParseEuros(text string) (Money, error) {
	m := eurosPattern.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return Money{}, fmt.Errorf("%q is not a euro amount", text)
	}
	// The pattern admits only digits, so the conversions cannot fail.
	whole, _ := strconv.ParseInt(m[1], 10, 64)
	cents, _ := strconv.ParseInt((m[2] + "00")[:2], 10, 64)
	amount := whole*100 + cents
	if len(m[2]) > 2 && m[2][2] >= '5' {
		amount++
	}
	return Money{AmountMinor: amount, Currency: EUR}, nil
}

var sizePattern = regexp.MustCompile(`^([0-9]{1,9})(?:\.([0-9]{1,3}))?$`)

// Sizes are decimal gigabytes, so a terabyte is 1000. A fraction of a gigabyte rounds half up, and a size that rounds
// to 0 is refused.
func ParseSizeGB(value, unit string) (int, error) {
	m := sizePattern.FindStringSubmatch(strings.TrimSpace(value))
	if m == nil {
		return 0, fmt.Errorf("%q is not a size", value)
	}
	// The pattern admits only digits, so the conversions cannot fail.
	whole, _ := strconv.Atoi(m[1])
	thousandths, _ := strconv.Atoi((m[2] + "000")[:3])
	milli := whole*1000 + thousandths
	var gigabytes int
	switch strings.ToUpper(strings.TrimSpace(unit)) {
	case "GB":
		gigabytes = (milli + 500) / 1000
	case "TB":
		gigabytes = milli
	default:
		return 0, fmt.Errorf("%q is not a size unit", unit)
	}
	if gigabytes == 0 {
		return 0, fmt.Errorf("%q %q rounds to 0 GB", value, unit)
	}
	return gigabytes, nil
}
