package center

import (
	"strings"
	"unicode/utf8"
)

const (
	weakReasonTooShort     = "too_short"
	weakReasonCommon       = "common_password"
	weakReasonContainsMail = "contains_email"
	weakReasonSequence     = "repeated_or_sequential"
	weakReasonSingleClass  = "single_char_class"
)

var commonWeakPasswords = map[string]struct{}{
	"password":    {},
	"12345678":    {},
	"123456789":   {},
	"1234567890":  {},
	"qwertyui":    {},
	"qwertyuiop":  {},
	"qwerty123":   {},
	"1q2w3e4r":    {},
	"1q2w3e4r5t":  {},
	"admin123":    {},
	"admin1234":   {},
	"admin888":    {},
	"root1234":    {},
	"letmein1":    {},
	"welcome1":    {},
	"iloveyou":    {},
	"abc12345":    {},
	"abcd1234":    {},
	"11111111":    {},
	"00000000":    {},
	"88888888":    {},
	"66666666":    {},
	"passw0rd":    {},
	"password1":   {},
	"password123": {},
	"p@ssw0rd":    {},
	"p@ssword":    {},
	"changeme":    {},
	"weir1234":    {},
	"weiradmin":   {},
	"migate123":   {},
	"1234qwer":    {},
	"qwer1234":    {},
	"zxcvbnm1":    {},
	"asdfghjk":    {},
	"a1234567":    {},
	"a12345678":   {},
	"test1234":    {},
	"user1234":    {},
}

var keyboardSequences = []string{
	"qwertyuiopasdfghjklzxcvbnm",
	"mnbvcxzlkjhgfdsapoiuytrewq",
	"1qaz2wsx3edc4rfv5tgb6yhn7ujm8ik,9ol.0p;/",
	"/;p0.lo9,ki8mju7nhy6bgt5vfr4cde3xsw2zaq1",
	"zyxwvutsrqponmlkjihgfedcba",
}

// assessAccountPassword 在内存中判定密码是否偏弱及首要原因码，仅用于提醒，不记录或返回明文密码。
func assessAccountPassword(password, email string) (bool, string) {
	runes := []rune(password)
	if len(runes) < 8 {
		return true, weakReasonTooShort
	}

	normalized := strings.ToLower(strings.TrimSpace(password))
	if _, ok := commonWeakPasswords[normalized]; ok {
		return true, weakReasonCommon
	}

	lowerPw := strings.ToLower(password)
	normEmail := strings.ToLower(strings.TrimSpace(email))
	if normEmail != "" {
		local, _, hasAt := strings.Cut(normEmail, "@")
		if strings.Contains(lowerPw, normEmail) || (hasAt && utf8.RuneCountInString(local) >= 3 && strings.Contains(lowerPw, local)) {
			return true, weakReasonContainsMail
		}
	}

	if hasLowEntropyPattern(runes, lowerPw) {
		return true, weakReasonSequence
	}

	if len(runes) < 12 && countPasswordClasses(runes) <= 1 {
		return true, weakReasonSingleClass
	}
	return false, ""
}

func hasLowEntropyPattern(runes []rune, lowerPw string) bool {
	distinct := make(map[rune]struct{}, len(runes))
	for _, r := range runes {
		distinct[r] = struct{}{}
		if len(distinct) > 2 {
			break
		}
	}
	if len(distinct) <= 2 {
		return true
	}

	for period := 1; period <= 3; period++ {
		if len(runes) <= period {
			continue
		}
		periodic := true
		for i, r := range runes {
			if r != runes[i%period] {
				periodic = false
				break
			}
		}
		if periodic {
			return true
		}
	}

	if isASCIIStepSequence([]rune(lowerPw)) {
		return true
	}

	for _, seq := range keyboardSequences {
		if strings.Contains(seq, lowerPw) {
			return true
		}
	}
	return false
}

func isASCIIStepSequence(lower []rune) bool {
	if len(lower) < 3 {
		return false
	}
	for _, r := range lower {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	asc, desc := true, true
	for i := 1; i < len(lower); i++ {
		diff := lower[i] - lower[i-1]
		if diff != 1 {
			asc = false
		}
		if diff != -1 {
			desc = false
		}
	}
	return asc || desc
}

func countPasswordClasses(runes []rune) int {
	var hasLower, hasUpper, hasDigit, hasOther bool
	for _, r := range runes {
		switch {
		case r >= 'a' && r <= 'z':
			hasLower = true
		case r >= 'A' && r <= 'Z':
			hasUpper = true
		case r >= '0' && r <= '9':
			hasDigit = true
		default:
			hasOther = true
		}
	}
	classes := 0
	for _, b := range []bool{hasLower, hasUpper, hasDigit, hasOther} {
		if b {
			classes++
		}
	}
	return classes
}
