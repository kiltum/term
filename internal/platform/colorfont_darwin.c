//go:build darwin

#include <CoreGraphics/CoreGraphics.h>
#include <CoreText/CoreText.h>
#include <math.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// A CTFontRef carries initialized color-font tables. Creating a fresh font per
// cell made Noto Color Emoji take about a second per distinct emoji; reusing
// the same instance makes later clusters sub-millisecond. The cache is tiny
// (families x a few zoom levels) and lives for the process.
#define TERM_FONT_CACHE 16
typedef struct {
	char name[128];
	int size;
	CTFontRef font;
} term_font_entry;

static term_font_entry term_fonts[TERM_FONT_CACHE];
static int term_font_count = 0;
static pthread_mutex_t term_fonts_mu = PTHREAD_MUTEX_INITIALIZER;

// term_get_font returns a font for name at size. owned is set when the caller
// must release it (cache full); cached entries are process-lifetime.
static CTFontRef term_get_font(const char *name, int size, int *owned) {
	*owned = 0;
	pthread_mutex_lock(&term_fonts_mu);
	for (int i = 0; i < term_font_count; i++) {
		if (term_fonts[i].size == size && strcmp(term_fonts[i].name, name) == 0) {
			CTFontRef font = term_fonts[i].font;
			pthread_mutex_unlock(&term_fonts_mu);
			return font;
		}
	}
	CFStringRef cfname = CFStringCreateWithCString(kCFAllocatorDefault, name, kCFStringEncodingUTF8);
	CTFontRef font = cfname == NULL ? NULL : CTFontCreateWithName(cfname, size, NULL);
	if (cfname != NULL) {
		CFRelease(cfname);
	}
	if (font != NULL && term_font_count < TERM_FONT_CACHE) {
		term_font_entry *entry = &term_fonts[term_font_count++];
		snprintf(entry->name, sizeof(entry->name), "%s", name);
		entry->size = size;
		entry->font = font;
	} else {
		*owned = 1;
	}
	pthread_mutex_unlock(&term_fonts_mu);
	return font;
}

static void term_release_font(CTFontRef font, int owns) {
	if (owns && font != NULL) {
		CFRelease(font);
	}
}

// term_render_color_glyph draws the emoji cluster utf8 into out (width*height
// premultiplied RGBA, stride width*4). It returns 1 only when CoreText resolves
// the string to a color emoji font and the glyph actually draws. Non-emoji
// strings return 0 so the caller keeps its monochrome path.
int term_render_color_glyph(const void *utf8, int len, const char *font_name, int size, int width, int height, unsigned char *out) {
	if (len <= 0 || size <= 0 || width <= 0 || height <= 0 || out == NULL) {
		return 0;
	}
	CFStringRef str = CFStringCreateWithBytes(kCFAllocatorDefault, utf8, len, kCFStringEncodingUTF8, false);
	if (str == NULL) {
		return 0;
	}
	CFRange range = CFRangeMake(0, CFStringGetLength(str));
	CTFontRef font = NULL;
	int owns_font = 0;
	if (font_name != NULL && font_name[0] != '\0') {
		font = term_get_font(font_name, size, &owns_font);
	} else {
		CTFontRef base = CTFontCreateUIFontForLanguage(kCTFontUIFontSystem, size, NULL);
		if (base != NULL) {
			font = CTFontCreateForString(base, str, range);
			CFRelease(base);
			owns_font = 1;
		}
	}
	if (font == NULL) {
		CFRelease(str);
		return 0;
	}
	CFStringRef ps = CTFontCopyPostScriptName(font);
	char name[128] = {0};
	Boolean isEmoji = false;
	if (ps != NULL) {
		if (CFStringGetCString(ps, name, sizeof(name), kCFStringEncodingUTF8)) {
			isEmoji = strstr(name, "Emoji") != NULL;
		}
		CFRelease(ps);
	}
	if (!isEmoji) {
		term_release_font(font, owns_font);
		CFRelease(str);
		return 0;
	}

	CFStringRef keys[] = {kCTFontAttributeName};
	CFTypeRef values[] = {font};
	CFDictionaryRef attrs = CFDictionaryCreate(kCFAllocatorDefault,
		(const void **)keys, (const void **)values, 1,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFAttributedStringRef astr = CFAttributedStringCreate(kCFAllocatorDefault, str, attrs);
	CTLineRef line = astr == NULL ? NULL : CTLineCreateWithAttributedString(astr);
	if (line == NULL) {
		if (attrs != NULL) CFRelease(attrs);
		if (astr != NULL) CFRelease(astr);
		term_release_font(font, owns_font);
		CFRelease(str);
		return 0;
	}

	CGFloat ascent = 0, descent = 0, leading = 0;
	double textW = CTLineGetTypographicBounds(line, &ascent, &descent, &leading);
	double textH = ascent + descent;
	if (textW <= 0 || textH <= 0) {
		CFRelease(line);
		CFRelease(astr);
		CFRelease(attrs);
		term_release_font(font, owns_font);
		CFRelease(str);
		return 0;
	}

	CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
	CGContextRef ctx = CGBitmapContextCreate(out, width, height, 8, (size_t)width * 4u, cs,
		kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
	CGColorSpaceRelease(cs);
	if (ctx == NULL) {
		CFRelease(line);
		CFRelease(astr);
		CFRelease(attrs);
		term_release_font(font, owns_font);
		CFRelease(str);
		return 0;
	}
	CGContextClearRect(ctx, CGRectMake(0, 0, width, height));
	CGContextSetShouldAntialias(ctx, true);
	CGContextSetAllowsAntialiasing(ctx, true);
	CGContextSetShouldSmoothFonts(ctx, true);
	CGContextSetAllowsFontSmoothing(ctx, true);
	CGContextSetShouldSubpixelPositionFonts(ctx, true);
	CGContextSetShouldSubpixelQuantizeFonts(ctx, true);

	CGContextSetTextMatrix(ctx, CGAffineTransformIdentity);

	// Scale down when the shaped cluster is wider or taller than the cell.
	double scale = 1.0;
	if (textW > width) {
		scale = width / textW;
	}
	if (textH * scale > height) {
		scale = height / textH;
	}
	if (scale < 1.0) {
		CGContextScaleCTM(ctx, scale, scale);
	}
	double w = width / scale;
	double h = height / scale;
	// CoreText draws y-up from the baseline. Placing the baseline one descent
	// above the bottom of the centered line box makes the glyph fill the cell
	// upright; CGBitmapContext's memory rows already match the image's top-down
	// order, so no context flip is applied.
	CGContextSetTextPosition(ctx, (w - textW) / 2.0, (h - textH) / 2.0 + descent);
	CTLineDraw(line, ctx);
	CGContextFlush(ctx);

	CGContextRelease(ctx);
	CFRelease(line);
	CFRelease(astr);
	CFRelease(attrs);
	term_release_font(font, owns_font);
	CFRelease(str);
	return 1;
}
