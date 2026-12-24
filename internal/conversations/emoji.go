package conversations

import "unicode/utf8"

const (
	maxEmojiBytes   = 64
	maxEmojiJoined  = 4
	zeroWidthJoin   = 0x200D
	emojiStyle      = 0xFE0F
	keycapMark      = 0x20E3
	blackFlag       = 0x1F3F4
	cancelTag       = 0xE007F
	firstTag        = 0xE0020
	lastTag         = 0xE007E
	firstSkinTone   = 0x1F3FB
	lastSkinTone    = 0x1F3FF
	firstRegional   = 0x1F1E6
	lastRegional    = 0x1F1FF
	firstSupplement = 0x10000
)

var pictographs = [][2]rune{
	{0x00A9, 0x00A9}, {0x00AE, 0x00AE}, {0x203C, 0x203C}, {0x2049, 0x2049}, {0x2122, 0x2122}, {0x2139, 0x2139},
	{0x2194, 0x2199}, {0x21A9, 0x21AA}, {0x231A, 0x231B}, {0x2328, 0x2328}, {0x23CF, 0x23CF}, {0x23E9, 0x23F3},
	{0x23F8, 0x23FA}, {0x24C2, 0x24C2}, {0x25AA, 0x25AB}, {0x25B6, 0x25B6}, {0x25C0, 0x25C0}, {0x25FB, 0x25FE},
	{0x2600, 0x27BF}, {0x2934, 0x2935}, {0x2B05, 0x2B07}, {0x2B1B, 0x2B1C}, {0x2B50, 0x2B50}, {0x2B55, 0x2B55},
	{0x3030, 0x3030}, {0x303D, 0x303D}, {0x3297, 0x3297}, {0x3299, 0x3299},
	{0x1F004, 0x1F004}, {0x1F0CF, 0x1F0CF}, {0x1F170, 0x1F171}, {0x1F17E, 0x1F17F}, {0x1F18E, 0x1F18E},
	{0x1F191, 0x1F19A}, {0x1F201, 0x1F202}, {0x1F21A, 0x1F21A}, {0x1F22F, 0x1F22F}, {0x1F232, 0x1F23A},
	{0x1F250, 0x1F251}, {0x1F300, firstSkinTone - 1}, {lastSkinTone + 1, 0x1F64F}, {0x1F680, 0x1F6FF},
	{0x1F7E0, 0x1F7EB}, {0x1F7F0, 0x1F7F0}, {0x1F90C, 0x1F9FF}, {0x1FA70, 0x1FAFF},
}

var presentedAsEmoji = [][2]rune{
	{0x231A, 0x231B}, {0x23E9, 0x23EC}, {0x23F0, 0x23F0}, {0x23F3, 0x23F3}, {0x25FD, 0x25FE}, {0x2614, 0x2615},
	{0x2648, 0x2653}, {0x267F, 0x267F}, {0x2693, 0x2693}, {0x26A1, 0x26A1}, {0x26AA, 0x26AB}, {0x26BD, 0x26BE},
	{0x26C4, 0x26C5}, {0x26CE, 0x26CE}, {0x26D4, 0x26D4}, {0x26EA, 0x26EA}, {0x26F2, 0x26F3}, {0x26F5, 0x26F5},
	{0x26FA, 0x26FA}, {0x26FD, 0x26FD}, {0x2705, 0x2705}, {0x270A, 0x270B}, {0x2728, 0x2728}, {0x274C, 0x274C},
	{0x274E, 0x274E}, {0x2753, 0x2755}, {0x2757, 0x2757}, {0x2795, 0x2797}, {0x27B0, 0x27B0}, {0x27BF, 0x27BF},
	{0x2B1B, 0x2B1C}, {0x2B50, 0x2B50}, {0x2B55, 0x2B55},
}

func pictograph(r rune) bool { return inSpans(pictographs, r) }

func inSpans(spans [][2]rune, r rune) bool {
	for _, span := range spans {
		if r >= span[0] && r <= span[1] {
			return true
		}
	}
	return false
}

func regional(r rune) bool { return r >= firstRegional && r <= lastRegional }

func keycapBase(r rune) bool { return r == '#' || r == '*' || (r >= '0' && r <= '9') }

func CanonicalEmoji(s string) (string, bool) {
	if s == "" || len(s) > maxEmojiBytes || !utf8.ValidString(s) {
		return "", false
	}
	runes := []rune(s)
	switch {
	case regional(runes[0]):
		return s, len(runes) == 2 && regional(runes[1])
	case keycapBase(runes[0]):
		rest := runes[1:]
		if len(rest) > 0 && rest[0] == emojiStyle {
			rest = rest[1:]
		}
		return string([]rune{runes[0], emojiStyle, keycapMark}), len(rest) == 1 && rest[0] == keycapMark
	}
	var out []rune
	for joined := 0; ; joined++ {
		end, ok := pictographAt(runes, 0)
		if !ok || joined == maxEmojiJoined {
			return "", false
		}
		out = append(out, styled(runes[:end])...)
		runes = runes[end:]
		if len(runes) == 0 {
			return string(out), true
		}
		if runes[0] != zeroWidthJoin {
			return "", false
		}
		out = append(out, zeroWidthJoin)
		runes = runes[1:]
	}
}

func styled(element []rune) []rune {
	switch {
	case element[0] >= firstSupplement, len(element) > 1 && element[1] != emojiStyle:
		return element
	case inSpans(presentedAsEmoji, element[0]):
		return element[:1]
	}
	return []rune{element[0], emojiStyle}
}

func pictographAt(runes []rune, i int) (int, bool) {
	if i >= len(runes) || !pictograph(runes[i]) {
		return i, false
	}
	base := runes[i]
	i++
	if i < len(runes) && (runes[i] == emojiStyle || skinTone(runes[i])) {
		i++
	}
	if base != blackFlag || i >= len(runes) || !tag(runes[i]) {
		return i, true
	}
	return tagSequenceEnd(runes, i)
}

func skinTone(r rune) bool { return r >= firstSkinTone && r <= lastSkinTone }

func tag(r rune) bool { return r >= firstTag && r <= lastTag }

func tagSequenceEnd(runes []rune, i int) (int, bool) {
	for i < len(runes) && tag(runes[i]) {
		i++
	}
	if i >= len(runes) || runes[i] != cancelTag {
		return i, false
	}
	return i + 1, true
}
