//go:build darwin

package main

/*
#cgo LDFLAGS: -framework Carbon -framework Foundation
#include <Carbon/Carbon.h>
#include <dispatch/dispatch.h>
#include <stdlib.h>

static OSStatus dialSelectInput(const char *language) {
	__block OSStatus status = -1;
	dispatch_sync(dispatch_get_main_queue(), ^{
		CFStringRef lang = CFStringCreateWithCString(NULL, language, kCFStringEncodingUTF8);
		const void *keys[] = {kTISPropertyInputSourceType, kTISPropertyInputSourceIsEnabled, kTISPropertyInputSourceIsSelectCapable};
		const void *values[] = {kTISTypeKeyboardLayout, kCFBooleanTrue, kCFBooleanTrue};
		CFDictionaryRef filter = CFDictionaryCreate(NULL, keys, values, 3,
			&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
		CFArrayRef sources = TISCreateInputSourceList(filter, false);
		TISInputSourceRef selected = NULL;
		CFStringRef selectedID = NULL;
		for (CFIndex i = 0; sources && i < CFArrayGetCount(sources); i++) {
			TISInputSourceRef source = (TISInputSourceRef)CFArrayGetValueAtIndex(sources, i);
			CFArrayRef languages = TISGetInputSourceProperty(source, kTISPropertyInputSourceLanguages);
			CFStringRef sourceID = TISGetInputSourceProperty(source, kTISPropertyInputSourceID);
			if (languages && sourceID && CFArrayContainsValue(languages, CFRangeMake(0, CFArrayGetCount(languages)), lang)
				&& (!selectedID || CFStringCompare(sourceID, selectedID, 0) == kCFCompareLessThan)) {
				selected = source;
				selectedID = sourceID;
			}
		}
		if (selected) status = TISSelectInputSource(selected);
		if (sources) CFRelease(sources);
		CFRelease(filter);
		CFRelease(lang);
	});
	return status;
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

type darwinDialActions struct {
	dialMedia
}

var _ IDialActions = darwinDialActions{}

func (darwinDialActions) input(language string) error {
	lang := C.CString(language)
	defer C.free(unsafe.Pointer(lang))
	switch status := C.dialSelectInput(lang); status {
	case 0:
		return nil
	case -1:
		return fmt.Errorf("no enabled macOS keyboard layout for %s", language)
	default:
		return fmt.Errorf("TISSelectInputSource(%s): %d", language, int(status))
	}
}
