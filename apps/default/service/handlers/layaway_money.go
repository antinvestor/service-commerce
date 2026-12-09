// Copyright 2023-2026 Ant Investor Ltd
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package handlers

import (
	"strconv"
	"strings"
)

const (
	nanosPerUnit    = 1_000_000_000
	defaultExponent = 2
	thousandsGroup  = 3
	decimalBase     = 10
	maxNanoExponent = 9
	zeroExponent    = 0
	threeExponent   = 3
)

// currencyExponents are the ISO 4217 minor-unit exponents that are not 2,
// for the currencies billing plans are issued in (as billing's
// roundToCurrency has them).
//
//nolint:gochecknoglobals // immutable lookup table
var currencyExponents = map[string]int{
	"BIF": zeroExponent, "CLP": zeroExponent, "DJF": zeroExponent, "GNF": zeroExponent,
	"ISK": zeroExponent, "JPY": zeroExponent, "KMF": zeroExponent, "KRW": zeroExponent,
	"PYG": zeroExponent, "RWF": zeroExponent, "UGX": zeroExponent, "VND": zeroExponent,
	"VUV": zeroExponent, "XAF": zeroExponent, "XOF": zeroExponent, "XPF": zeroExponent,
	"BHD": threeExponent, "IQD": threeExponent, "JOD": threeExponent, "KWD": threeExponent,
	"LYD": threeExponent, "OMR": threeExponent, "TND": threeExponent,
}

// currencyExponent is the number of minor-unit digits of currency.
func currencyExponent(currency string) int {
	if e, ok := currencyExponents[strings.ToUpper(currency)]; ok {
		return e
	}
	return defaultExponent
}

// minorNanos is one minor unit of currency in nanos: 10_000_000 for KES,
// 1_000_000_000 for UGX, 1_000_000 for BHD.
func minorNanos(currency string) int64 {
	n := int64(nanosPerUnit)
	for range currencyExponent(currency) {
		n /= decimalBase
	}
	return n
}

// humanAmount renders nanos in currency's minor units with thousands
// separators, showing the fraction only when there is one: "6,000",
// "2,666.67", "26.667" (BHD), "26,667" (UGX). It rounds half up to the
// minor unit.
func humanAmount(nanos int64, currency string) string {
	sign := ""
	if nanos < 0 {
		sign, nanos = "-", -nanos
	}
	unit := minorNanos(currency)
	half := unit / 2 //nolint:mnd // round half up
	minor := (nanos + half) / unit
	exp := currencyExponent(currency)
	scale := int64(1)
	for range exp {
		scale *= decimalBase
	}
	whole := strconv.FormatInt(minor/scale, decimalBase)
	for i := len(whole) - thousandsGroup; i > 0; i -= thousandsGroup {
		whole = whole[:i] + "," + whole[i:]
	}
	if frac := minor % scale; frac != 0 && exp > 0 && exp <= maxNanoExponent {
		digits := strconv.FormatInt(frac, decimalBase)
		return sign + whole + "." + strings.Repeat("0", exp-len(digits)) + digits
	}
	return sign + whole
}
