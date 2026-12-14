package config

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Size is a number of bytes.
type Size int64

// DefaultMemoryLimit leaves a Go test binary about 3 GiB of heap: its runtime reserves most of the first GiB of
// address space before any test runs.
const DefaultMemoryLimit Size = 4 << 30

const decimalDigits = "0123456789"

var sizeUnits = map[string]int64{
	"":    1,
	"B":   1,
	"KB":  1e3,
	"MB":  1e6,
	"GB":  1e9,
	"TB":  1e12,
	"KiB": 1 << 10,
	"MiB": 1 << 20,
	"GiB": 1 << 30,
	"TiB": 1 << 40,
}

// ParseSize reads a whole number of bytes with an optional unit right after it: B, the decimal KB, MB, GB, TB or
// the binary KiB, MiB, GiB, TiB. A sign, a fraction, a space, any other unit and a size past the int64 range
// are errors.
func ParseSize(text string) (Size, error) {
	unit := strings.TrimLeft(text, decimalDigits)
	factor, known := sizeUnits[unit]
	count, err := strconv.ParseInt(strings.TrimSuffix(text, unit), 10, 64)
	if err != nil || !known {
		return 0, fmt.Errorf("size %q is not a number of bytes such as 4GiB, 512MiB or 2000000", text)
	}
	if count > math.MaxInt64/factor {
		return 0, fmt.Errorf("size %q is too large", text)
	}
	return Size(count * factor), nil
}

// binaryUnits are the units String writes, from the largest down.
var binaryUnits = []string{"TiB", "GiB", "MiB", "KiB"}

// String writes the size in the largest binary unit it reaches, with one decimal unless that is 0, such as
// 1.5GiB, 10GiB or 512B.
func (s Size) String() string {
	for _, unit := range binaryUnits {
		factor := sizeUnits[unit]
		if int64(s) < factor {
			continue
		}
		return strings.TrimSuffix(strconv.FormatFloat(float64(s)/float64(factor), 'f', 1, 64), ".0") + unit
	}
	return strconv.FormatInt(int64(s), 10) + "B"
}

// UnmarshalText lets a configuration give the size as a string, or as a bare integer of bytes.
func (s *Size) UnmarshalText(text []byte) error {
	size, err := ParseSize(string(text))
	if err != nil {
		return err
	}
	*s = size
	return nil
}
