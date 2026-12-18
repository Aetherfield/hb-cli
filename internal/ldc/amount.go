package ldc

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Amount is LDC in hundredths, so that no sum ever goes through a float.
type Amount int64

var amountRe = regexp.MustCompile(`^(0|[1-9][0-9]{0,11})(\.[0-9]{1,2})?$`)

// ParseAmount reads "10", "10.5" or "10.50"; more than two decimals, signs,
// exponents and zero are refused.
func ParseAmount(s string) (Amount, error) {
	a, err := parseAmount(s)
	if err == nil && a == 0 {
		err = errors.New("数量要大于 0")
	}
	return a, err
}

func parseAmount(s string) (Amount, error) {
	if !amountRe.MatchString(s) {
		return 0, fmt.Errorf("数量 %q 写得不对：要像 10 或 10.50，最多两位小数", s)
	}
	whole, frac, _ := strings.Cut(s, ".")
	n, err := strconv.ParseInt(whole+(frac + "00")[:2], 10, 64)
	return Amount(n), err
}

func (a Amount) String() string { return fmt.Sprintf("%d.%02d", int64(a)/100, int64(a)%100) }
