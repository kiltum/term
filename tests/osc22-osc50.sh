#!/bin/sh
# Interactive OSC 22 pointer-shape and OSC 50 font-change check.
#
# Run inside term:
#
#     sh tests/osc22-osc50.sh
#
# OSC 22 is always active. OSC 50 only changes the font when both
# `font-osc50 = true` is set and the named family is installed, so the font
# section prints the expected behavior before sending each sequence.
#
# Set NO_PAUSE=1 for a non-interactive pass and TERM_CONFIG=path to inspect the
# same config file the running term was started with.

set -u

term_bin=${TERM_BIN:-term}
config_arg=""
if [ -n "${TERM_CONFIG:-}" ]; then
	config_arg="-config $TERM_CONFIG"
fi

osc50_state=unknown
if command -v "$term_bin" >/dev/null 2>&1 || [ -x "$term_bin" ]; then
	if $term_bin $config_arg -dump-config 2>/dev/null | grep -q '^font-osc50 = true'; then
		osc50_state=on
	else
		osc50_state=off
	fi
fi

pause() {
	if [ "${NO_PAUSE:-0}" = "1" ] || [ ! -t 0 ]; then
		sleep 1
		printf '\n'
		return
	fi
	printf ' press Enter to continue... '
	read -r _ || true
	printf '\n'
}

reset_terminal() {
	printf '\033]22;default\007\033]50;\007'
}
trap reset_terminal EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

printf '\nOSC 22 / OSC 50 behaviour check\n'
printf '================================\n\n'
printf 'Move the pointer anywhere in this terminal pane and press Enter for each\n'
printf 'shape. OSC 22 is pane-wide, not line-wide; it does not affect the tab bar\n'
printf 'or the pane separators.\n\n'

shape() {
	printf '\033]22;%s\007' "$1"
	printf 'OSC 22 -> %-14s move the pointer anywhere in this pane;' "$1"
	pause
}

shape default
shape text
shape pointer
shape crosshair
shape wait
shape progress
shape not-allowed
shape grab
shape grabbing
shape col-resize
shape row-resize
shape none
shape default
shape not-a-real-shape

printf 'OSC 22 -> default (unknown names also fall back to the default)\n\n'

printf 'OSC 50 font changes\n'
printf '%s\n' '-------------------'
if [ "$osc50_state" = "on" ]; then
	printf 'font-osc50 is enabled. Expect this entire pane to change font when the\n'
	printf 'family is installed, and the pane grid/PTY to resize to the new cell\n'
	printf 'metrics.\n\n'
elif [ "$osc50_state" = "off" ]; then
	printf 'font-osc50 is disabled (the default). Expect no visible change.\n'
	printf 'Enable it in the config, then reload with Cmd+Alt+R or SIGHUP:\n\n'
	printf '    font-osc50 = true\n\n'
else
	printf 'Could not inspect the running config. OSC 50 only applies when\n'
	printf 'font-osc50 = true and the family is installed.\n\n'
fi

font() {
	printf '\033]50;%s\007' "$1"
	printf 'OSC 50 -> %-10s sample: ABCD ijkl 0123 www\n' "$1"
	pause
}

font "Menlo"
font "Fira Code"
font "Monaco"

printf '\033]50;\007'
printf 'OSC 50 -> reset to the configured terminal font\n\n'
printf 'Done. Pointer and font state have been restored.\n'
