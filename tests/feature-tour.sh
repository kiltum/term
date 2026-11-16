#!/bin/sh
# A guided, mostly visual tour of term's user-visible features.
#
# Run inside term:
#
#     sh tests/feature-tour.sh
#
# NO_PAUSE=1 runs straight through. TERM_BIN selects the binary used for
# `term icat` (default: term). The script restores colors, cursor and modes on
# exit. Optional image files tested here: tests/rose_small.jpg, tests/rose.jpg
# and tests/horse.gif.

set -u

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo_root=$(dirname "$script_dir")
image_dir="$repo_root/tests"
# A fresh checkout often has only ./bin/term and no PATH entry.
PATH="$repo_root/bin:$PATH"
export PATH
if [ -n "${TERM_BIN:-}" ]; then
	term_bin=$TERM_BIN
elif command -v term >/dev/null 2>&1; then
	term_bin=term
elif [ -x "$repo_root/bin/term" ]; then
	term_bin="$repo_root/bin/term"
elif [ -x "./bin/term" ]; then
	term_bin=./bin/term
elif [ -x "../bin/term" ]; then
	term_bin=../bin/term
else
	term_bin=term
fi

pause() {
	if [ "${NO_PAUSE:-0}" = "1" ] || [ ! -t 0 ]; then
		sleep 1
		printf '\n'
		return
	fi
	printf ' press Enter... '
	read -r _ || true
	printf '\n'
}

section() {
	printf '\n\033[1;36m== %s ==\033[0m\n' "$1"
}

# rainbow_color N sets r/g/b to an HSV-like rainbow color for 0..255.
rainbow_color() {
	h=$(( $1 / 43 ))
	f=$(( $1 - 43*h ))
	t=$(( f * 255 / 43 ))
	q=$(( 255 - t ))
	case $h in
	0) r=255; g=$t; b=0 ;;
	1) r=$q; g=255; b=0 ;;
	2) r=0; g=255; b=$t ;;
	3) r=0; g=$q; b=255 ;;
	4) r=$t; g=0; b=255 ;;
	*) r=255; g=0; b=$q ;;
	esac
}

reset_terminal() {
	printf '\033[0m\033[?25h\033[?1000l\033[?1002l\033[?1003l\033[?1004l\033[?1006l\033[?2004l\033[?2026l\033[0 q\033]22;default\007\033]50;\007\033_Ga=d\033\\'
}
trap reset_terminal EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

printf '\033[2J\033[H\033[0m'
printf '\033[1mterm feature tour\033[0m\n'
printf 'Everything below is rendered by the terminal. Pause and inspect each block.\n'

section "16 ANSI colors"
for c in 30 31 32 33 34 35 36 37; do printf '\033[%dm  ' "$c"; done
printf '\033[0m  '
for c in 90 91 92 93 94 95 96 97; do printf '\033[%dm  ' "$c"; done
printf '\033[0m\n'
for c in 40 41 42 43 44 45 46 47; do printf '\033[%dm  ' "$c"; done
printf '\033[0m  '
for c in 100 101 102 103 104 105 106 107; do printf '\033[%dm  ' "$c"; done
printf '\033[0m\n'

section "256 colors and truecolor"
printf 'xterm palette: '
for i in 16 21 27 33 39 45 51 57 63 69 75 81 87 93 99 105 111 117 123 129 135 141 147 153 159 165 171 177 183 189 195 201 207 213 219 225 231; do
	printf '\033[48;5;%dm  ' "$i"
done
printf '\033[0m\n'
printf 'Truecolor red ramp:   '
i=0
while [ "$i" -le 255 ]; do
	printf '\033[48;2;%d;0;0m ' "$i"
	i=$((i + 4))
done
printf '\033[0m\n'
printf 'Truecolor green ramp: '
i=0
while [ "$i" -le 255 ]; do
	printf '\033[48;2;0;%d;0m ' "$i"
	i=$((i + 4))
done
printf '\033[0m\n'
printf 'Truecolor blue ramp:  '
i=0
while [ "$i" -le 255 ]; do
	printf '\033[48;2;0;0;%dm ' "$i"
	i=$((i + 4))
done
printf '\033[0m\n'
printf 'Truecolor rainbow:    '
i=0
while [ "$i" -le 255 ]; do
	rainbow_color "$i"
	printf '\033[48;2;%d;%d;%dm ' "$r" "$g" "$b"
	i=$((i + 4))
done
printf '\033[0m\n'
printf 'Truecolor text: '
i=0
for word in red green blue cyan magenta yellow white; do
	rainbow_color "$i"
	printf '\033[38;2;%d;%d;%dm%s ' "$r" "$g" "$b" "$word"
	i=$((i + 36))
done
printf '\033[0m\n'

section "SGR attributes"
printf '\033[1mbold\033[0m  \033[2mfaint\033[0m  \033[3mitalic\033[0m  \033[4munderline\033[0m  \033[7mreverse\033[0m  conceal: [\033[8mHIDDEN TEXT\033[0m]  \033[9mstrike\033[0m  \033[53moverline\033[0m\n'
printf 'underline styles: \033[4:1msingle\033[0m  \033[4:2mdouble\033[0m  \033[4:3mcurly\033[0m  \033[4:4mdotted\033[0m  \033[4:5mdashed\033[0m\n'
printf 'underline color: \033[4m\033[58;5;196mred\033[0m  \033[4m\033[58;5;46mgreen\033[0m\n'
printf 'combinations: \033[1;4;38;5;214mbold underline\033[0m  \033[7;31mreverse red\033[0m\n'

section "Cell widths and Unicode"
printf 'ASCII 0123456789  CJK \344\275\240\345\245\275\344\270\226\347\225\214  emoji \360\237\230\200\360\237\232\200\n'
printf 'combining: e\314\201 a\314\212 o\314\210  flag: \360\237\207\272\360\237\207\270  ZWJ: \360\237\221\250\342\200\215\360\237\221\251\342\200\215\360\237\221\247\342\200\215\360\237\221\246\n'
printf 'mode 2027 is on by default: flags and ZWJ families occupy one width-two cluster.\n'
printf 'Reset it with ESC[?2027l for xterm/wcwidth cell behavior.\n'

section "Fonts and ligatures"
printf 'Set font-family = "Fira Code" and font-ligatures = true, reload (Cmd+Alt+R),\n'
printf 'then compare: -> => != === www  (they should be composed glyphs).\n'
printf 'Missing glyphs use the fallback chain; color emoji use the color rasterizer.\n'

section "Cursor styles"
for spec in "1|block cursor, blinking" "2|block cursor, steady" "3|underline (underscore) cursor, blinking" "4|underline (underscore) cursor, steady" "5|bar (line) cursor, blinking" "6|bar (line) cursor, steady"; do
	code=${spec%%|*}
	label=${spec#*|}
	printf '\033[%s q%s\n' "$code" "$label"
	pause
done
printf '\033[0 q'

section "Tabs, splits and focus"
printf 'Try: Cmd+T (new tab), Cmd+D / Cmd+Shift+D (split), Cmd+[ / Cmd+] (cycle panes),\n'
printf 'Cmd+Alt+arrow (directional focus), Cmd+W (close pane), Cmd+Shift+W (close tab),\n'
printf 'Cmd+Alt+R or SIGHUP (reload config). Drag a split divider to resize.\n'
pause

section "Selection, search, clipboard and paste"
printf 'Drag to select; double/triple click for word/line; Cmd+C copies. Cmd+F searches,\n'
printf 'Cmd+G / Cmd+Shift+G navigate, Escape clears. Cmd+V pastes. Try a multiline paste.\n'
printf 'OSC 52 write request (policy may ask for confirmation):\n'
printf '\033]52;c;%s\a' "$(printf hello | base64)"
printf 'OSC 52 reads are always denied by term.\n'
pause

section "Notifications and bell"
printf '\033]9;term feature tour notification\a'
printf 'A notification was requested (rate-limited); a BEL follows.\n'
printf '\a'

section "Hyperlinks"
printf 'OSC 8 link: '
printf '\033]8;;https://example.com\033\\example.com\033]8;;\033\\'
printf '  (Command-click / Ctrl-click, then confirm)\n'
printf 'These stay plain: file:///etc/passwd, javascript:alert(1)\n'
pause

section "Inline images (term icat)"
if command -v "$term_bin" >/dev/null 2>&1 || [ -x "$term_bin" ]; then
	if [ -f "$image_dir/rose_small.jpg" ]; then
		printf 'Small JPEG via kitty direct placement:\n'
		"$term_bin" icat "$image_dir/rose_small.jpg"
	fi
	if [ -f "$image_dir/rose.jpg" ]; then
		printf 'Large JPEG, fit to the terminal:\n'
		"$term_bin" icat "$image_dir/rose.jpg"
	fi
	if [ -f "$image_dir/rose_small.jpg" ]; then
		printf 'Same image via U+10EEEE Unicode placeholders:\n'
		"$term_bin" icat --unicode-placeholder "$image_dir/rose_small.jpg"
	fi
	if [ -f "$image_dir/horse.gif" ]; then
		printf 'Animated GIF via kitty animation frames (full frames):\n'
		"$term_bin" icat "$image_dir/horse.gif"
	fi
else
	printf 'term binary not found; set TERM_BIN=./bin/term and rerun this section.\n'
fi
if command -v img2sixel >/dev/null 2>&1 && [ -f "$image_dir/rose_small.jpg" ]; then
	printf 'Sixel via img2sixel:\n'
	img2sixel "$image_dir/rose_small.jpg"
else
	printf 'Sixel emitter not installed (optional; term supports DCS sixel).\n'
fi

section "Mouse, focus and OSC 22/50"
printf '\033[?1000h\033[?1002h\033[?1003h\033[?1004h\033[?1006h'
printf 'Mouse reporting is enabled now: click, drag and wheel. Focus events are enabled too.\n'
printf 'Pointer shapes: move the pointer over this pane; next shape in 2s.\n'
for shape in pointer crosshair wait progress not-allowed grab default; do
	printf '\033]22;%s\007' "$shape"
	sleep 2
done
printf '\033[?1000l\033[?1002l\033[?1003l\033[?1004l\033[?1006l'
printf 'OSC 50 font changes are enabled by default; set font-osc50 = false to disable.\n'
printf 'Run sh tests/osc22-osc50.sh for a focused pointer/font walkthrough.\n'
pause

section "Done"
printf 'Feature tour complete. Colors, cursor style, mouse/focus modes and pointer were reset.\n'
reset_terminal
