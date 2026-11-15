#!/bin/sh
# Print OSC 8 hyperlinks for testing term's URL handling.
#
# Run this inside term (it also works in any OSC 8 terminal):
#
#     sh tests/hyperlink-demo.sh
#
# On macOS, Command-click an underlined phrase. Where the platform shortcut is
# Ctrl, Ctrl-click. term shows the full URI and only opens it after you confirm.
# A bare URL is deliberately included to show that plain text is not detected.

print_link() {
	# $1 = URI, $2 = visible text, $3 = terminator (st or bel)
	if [ "$3" = "bel" ]; then
		printf '\033]8;;%s\007%s\033]8;;\007' "$1" "$2"
	else
		printf '\033]8;;%s\033\\%s\033]8;;\033\\' "$1" "$2"
	fi
}

printf '\nOSC 8 hyperlink demo\n'
printf '====================\n\n'

printf 'ST-terminated:  '
print_link 'https://example.com' 'example.com' st
printf '\n'

printf 'BEL-terminated: '
print_link 'https://example.com/bel' 'example.com/bel' bel
printf '\n'

printf 'mailto:         '
print_link 'mailto:user@example.com' 'user@example.com' st
printf '\n'

printf 'HTTPS uppercase: '
print_link 'HTTPS://example.com/path?q=1' 'uppercase scheme' st
printf '\n'

printf '\nBare text (no OSC 8, so no underline or click):\n'
printf '  https://example.com\n'

printf '\nRejected schemes (shown as plain text by policy):\n  '
print_link 'file:///etc/passwd' 'file:///etc/passwd' st
printf '\n  '
print_link 'javascript:alert(1)' 'javascript:alert(1)' st
printf '\n'

printf '\nCommand-click (macOS) or Ctrl-click a link to see the confirmation.\n'
