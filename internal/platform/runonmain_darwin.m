//go:build darwin

#import <dispatch/dispatch.h>
#import <stdint.h>

extern void termGoRunOnMain(uintptr_t h);

void term_dispatch_main(uintptr_t h) {
	dispatch_async(dispatch_get_main_queue(), ^{
		termGoRunOnMain(h);
	});
}
