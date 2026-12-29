// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// checkDetails refuses a line that the API would change: it could not be compared with what comes back, and the ask
// would be on a phone by then. What runs is sent as it is, and the API refuses what it cannot show.
func checkDetails(details AskDetailsInput) error {
	if !utf8.ValidString(details.Runs) {
		return configError("Details.Runs is not UTF-8, so it cannot be shown as it is")
	}
	for _, line := range []struct{ name, text string }{
		{"About", details.About}, {"Where", details.Where}, {"Changes", details.Changes}, {"Checks", details.Checks},
	} {
		if !isShownAsSent(line.text) {
			return configError("Details." + line.name + " must be one line, without spaces at its ends and characters nobody sees")
		}
	}
	return nil
}

// isShownAsSent says whether the API leaves a line as it is.
func isShownAsSent(line string) bool {
	if !utf8.ValidString(line) || strings.HasPrefix(line, " ") || strings.HasSuffix(line, " ") {
		return false
	}
	var before rune
	for _, r := range line {
		isOfSymbol := 0xFE00 <= r && r <= 0xFE0F && unicode.Is(unicode.So, before)
		if isUnseen(r) && !isOfSymbol {
			return false
		}
		before = r
	}
	return true
}

// isUnseen names the characters that the API takes out of a line.
func isUnseen(r rune) bool {
	switch {
	case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp):
		return true
	case r == 0x034F, r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5, r == 0x2065, r == 0x2800, r == 0x3164, r == 0xFFA0:
		return true
	default:
		return 0x180B <= r && r <= 0x180F || 0xFE00 <= r && r <= 0xFE0F || 0xFFF0 <= r && r <= 0xFFF8 || 0xE0000 <= r && r <= 0xE0FFF
	}
}

// showsDetails says whether an ask shows exactly the details that were sent, with nothing added. Only the ID in
// Replaces may change its case. When none were sent, there is nothing to compare.
func showsDetails(shown *AskDetails, sent AskDetailsInput) bool {
	if sent == (AskDetailsInput{}) {
		return true
	}
	if shown == nil {
		return false
	}
	hiddenParts := 0
	if sent.HiddenParts != nil {
		hiddenParts = *sent.HiddenParts
	}
	hasReplaces := isLine(shown.Replaces, sent.Replaces) ||
		shown.Replaces != nil && isASCII(*shown.Replaces) && isASCII(sent.Replaces) && sent.Replaces != "" &&
			strings.EqualFold(*shown.Replaces, sent.Replaces)
	return shown.Runs == sent.Runs && isLine(shown.RunsKind, sent.RunsKind) && isLine(shown.About, sent.About) &&
		isLine(shown.Where, sent.Where) && isLine(shown.Changes, sent.Changes) && isLine(shown.Checks, sent.Checks) &&
		shown.Permanent == sent.Permanent && shown.Tied == sent.Tied && shown.HiddenParts == hiddenParts && hasReplaces
}

// isASCII says whether a text can be an ID. When case is ignored, some other letters become one of an ID, as the sign for
// Kelvin does.
func isASCII(text string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII })
}

// isLine says whether a line of the details is the given one. An empty one means that there is none.
func isLine(shown *string, line string) bool {
	if shown == nil {
		return line == ""
	}
	return line != "" && *shown == line
}
