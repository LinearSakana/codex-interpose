package strategy

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func init() {
	register("mojibake", plain(func(_ Meta, s string) (string, string) { return mojibake(s) }))
}

// Only attempt re-encoding on suspicious runs. A normal Chinese sentence
// should never be "translated" just because GBK can encode it.
var suspect = regexp.MustCompile(`[\p{Han}\p{Katakana}\p{Hiragana}\x{E000}-\x{E4C5}]{3,}|[\x{0080}-\x{00FF}€‚ƒ„…†‡ˆ‰Š‹ŒŽ‘’“”•–—˜™š›œžŸ]{6,}`)
var gbSignal = regexp.MustCompile(`[\x{E000}-\x{E4C5}]|浣犲|涓栫|娴嬭|鏂囦|涔辩|绯荤|缂栫|鐩|鎴愬|鍛戒|杈撳|鐢ㄦ|璇锋|鎵ц|閿欒|鏃犳|鏁版|鍔犺|鏈嶅|璺|瀹屾|宸插|鏃堕|涓嬭`)
var lostRun = regexp.MustCompile(`�+|(?:锟斤拷)+`)
var escapeSample = regexp.MustCompile(`(?:\\u[[:xdigit:]]{4}){2,}`)

func repairRun(s string) string {
	first, _ := utf8.DecodeRuneInString(s)
	var bytes []byte
	if first < 256 || first >= 0x2000 && first < 0x2200 {
		for _, ch := range s {
			if ch <= 255 {
				bytes = append(bytes, byte(ch))
				continue
			}
			b, ok := charmap.Windows1252.EncodeRune(ch)
			if !ok {
				return s
			}
			bytes = append(bytes, b)
		}
	} else {
		if !gbSignal.MatchString(s) {
			return s
		}
		// Windows CP936 maps its two user-defined row ranges to private
		// Unicode code points, e.g. U+E15F in the corruption of "中文".
		encoder := simplifiedchinese.GBK.NewEncoder()
		for _, ch := range s {
			if ch >= 0xe000 && ch <= 0xe4c5 {
				off := ch - 0xe000
				row := off/94 + 0xaa
				if row > 0xaf {
					row += 0x48
				}
				bytes = append(bytes, byte(row), byte(off%94+0xa1))
			} else {
				b, err := encoder.String(string(ch))
				if err != nil {
					return s
				}
				bytes = append(bytes, b...)
			}
		}
	}
	if !utf8.Valid(bytes) {
		return s
	}
	out := string(bytes)
	han := 0
	for _, ch := range out {
		if unicode.Is(unicode.Han, ch) {
			han++
		} else if !unicode.IsPunct(ch) {
			return s
		}
	}
	if han < 2 {
		return s
	}
	return out
}

func mojibake(s string) (string, string) {
	if escapeSample.MatchString(s) {
		return s, "Unicode escape sample"
	}
	if len(s) > 2<<20 {
		return s, "over 2 MiB"
	}
	fixed, lost := 0, 0
	out := suspect.ReplaceAllStringFunc(s, func(run string) string {
		next := repairRun(run)
		if next != run {
			fixed++
		}
		return next
	})
	if strings.ContainsRune(out, utf8.RuneError) || strings.Contains(out, "锟斤拷") {
		out = lostRun.ReplaceAllStringFunc(out, func(run string) string {
			n := utf8.RuneCountInString(run)
			// Each 锟斤拷 is two UTF-8 replacement characters decoded as GBK.
			if strings.HasPrefix(run, "锟斤拷") {
				n = n / 3 * 2
			}
			lost += n
			return fmt.Sprintf("[乱码×%d]", n)
		})
	}
	if fixed+lost == 0 {
		return s, ""
	}
	var notes []string
	if fixed > 0 {
		notes = append(notes, fmt.Sprintf("疑似中文乱码，按 UTF-8 反解 %d 处，请核对原文", fixed))
	}
	if lost > 0 {
		notes = append(notes, fmt.Sprintf("%d 个替换字符已丢失，无法还原，建议用 UTF-8 重读", lost))
	}
	note := strings.Join(notes, "。")
	return out + "\n[interpose · " + note + "]", note
}
