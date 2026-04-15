// Package atascii provides ATASCII-to-Unix text conversion.
package atascii

// ToUnix converts ATASCII bytes to Unix text.
// 0x9B (ATASCII EOL) → '\n', 0x7F (ATASCII TAB) → '\t'.
// Other bytes passed through as Latin-1.
func ToUnix(data []byte) string {
	out := make([]byte, 0, len(data))
	for _, b := range data {
		switch b {
		case 0x9B:
			out = append(out, '\n')
		case 0x7F:
			out = append(out, '\t')
		default:
			out = append(out, b)
		}
	}
	return string(out)
}
