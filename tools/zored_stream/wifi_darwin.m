#import <CoreWLAN/CoreWLAN.h>
#import <dlfcn.h>
#import <objc/message.h>
#include "ax_darwin.h"
#include "wifi_darwin.h"

static CWInterface *wifi_iface(void) {
    return [[CWWiFiClient sharedWiFiClient] interface];
}

int wifi_requires_menu(void) {
    return [[NSProcessInfo processInfo] operatingSystemVersion].majorVersion >= 27;
}

static NSString *wifi_ax_string(AXUIElementRef element, const char *attribute) {
    char *value = ax_string(element, attribute);
    if (!value) return @"";
    NSString *result = [NSString stringWithUTF8String:value];
    free(value);
    return result;
}

static NSArray *wifi_ax_children(AXUIElementRef element, CFStringRef attribute) {
    CFTypeRef value = NULL;
    if (AXUIElementCopyAttributeValue(element, attribute, &value) != kAXErrorSuccess || !value) return @[];
    if (CFGetTypeID(value) == CFArrayGetTypeID()) return (__bridge NSArray *)CFAutorelease(value);
    CFRelease(value);
    return @[];
}

static AXUIElementRef wifi_ax_find(AXUIElementRef root, const char *attribute, const char *value, int match) {
    int truncated = 0;
    for (id name in @[@"AXExtrasMenuBar", @"AXMenuBar"]) {
        CFTypeRef bar = NULL;
        if (AXUIElementCopyAttributeValue(root, (__bridge CFStringRef)name, &bar) != kAXErrorSuccess || !bar) continue;
        AXUIElementRef element = ax_find_attr(bar, "AXMenuBarItem", attribute, value, match, 240, &truncated);
        CFRelease(bar);
        if (element) return (AXUIElementRef)CFAutorelease(element);
    }
    AXUIElementRef element = ax_find_attr(root, "AXMenuBarItem", attribute, value, match, 240, &truncated);
    return element ? (AXUIElementRef)CFAutorelease(element) : NULL;
}

static AXUIElementRef wifi_menu_extra(AXUIElementRef app, BOOL *direct) {
    AXUIElementRef item = wifi_ax_find(app, "AXIdentifier", "wifi", AX_MATCH_CONTAINS);
    if (item) {
        *direct = YES;
        return item;
    }
    item = wifi_ax_find(app, "AXDescription", "Control Center", AX_MATCH_PREFIX);
    if (!item) item = wifi_ax_find(app, "AXIdentifier", "controlcenter", AX_MATCH_CONTAINS);
    return item;
}

static AXUIElementRef wifi_ax_tile(AXUIElementRef element, int depth) {
    if (depth == 0) return NULL;
    if ([wifi_ax_string(element, "AXIdentifier") isEqualToString:@"controlcenter-wifi"]) return element;
    for (id child in wifi_ax_children(element, kAXChildrenAttribute)) {
        AXUIElementRef tile = wifi_ax_tile((__bridge AXUIElementRef)child, depth - 1);
        if (tile) return tile;
    }
    return NULL;
}

static AXError wifi_ax_details(AXUIElementRef tile) {
    CFArrayRef actions = NULL;
    AXError result = AXUIElementCopyActionNames(tile, &actions);
    if (result != kAXErrorSuccess) return result;
    result = kAXErrorActionUnsupported;
    for (NSString *action in (__bridge NSArray *)actions) {
        CFStringRef description = NULL;
        AXUIElementCopyActionDescription(tile, (__bridge CFStringRef)action, &description);
        BOOL details = description && [(__bridge NSString *)description localizedCaseInsensitiveContainsString:@"show details"];
        if (description) CFRelease(description);
        if (!details) continue;
        result = AXUIElementPerformAction(tile, (__bridge CFStringRef)action);
        break;
    }
    CFRelease(actions);
    return result;
}

static void wifi_ax_networks(AXUIElementRef element, NSMutableDictionary *networks, int depth) {
    if (depth == 0) return;
    NSString *identifier = wifi_ax_string(element, "AXIdentifier");
    NSString *prefix = @"wifi-network-";
    if ([identifier hasPrefix:prefix] && identifier.length > prefix.length) {
        networks[[identifier substringFromIndex:prefix.length]] = (__bridge id)element;
        return;
    }
    for (id child in wifi_ax_children(element, kAXChildrenAttribute)) {
        wifi_ax_networks((__bridge AXUIElementRef)child, networks, depth - 1);
    }
}

static char *wifi_ax_error(NSString *action, AXError result) {
    return strdup([NSString stringWithFormat:@"%@: AXError %d", action, result].UTF8String);
}

char *wifi_menu(const char *ssid, char **current, char **failure) {
    @autoreleasepool {
        *current = NULL;
        *failure = NULL;
        if (!ax_trusted(0)) {
            *failure = strdup("Wi-Fi menu requires Accessibility access for zored_stream");
            return NULL;
        }
        pid_t ccPID = ax_app_pid("com.apple.controlcenter");
        for (int i = 0; !ccPID && i < 10; i++) {
            [NSThread sleepForTimeInterval:0.1];
            ccPID = ax_app_pid("com.apple.controlcenter");
        }
        pid_t barPID = ax_app_pid("com.apple.MenuBarAgent");
        AXUIElementRef cc = ccPID ? (AXUIElementRef)CFAutorelease(ax_app(ccPID)) : NULL;
        AXUIElementRef bar = barPID ? (AXUIElementRef)CFAutorelease(ax_app(barPID)) : NULL;
        if (!cc) {
            *failure = strdup("Control Center process is unavailable");
            return NULL;
        }
        NSArray *windows = wifi_ax_children(cc, kAXWindowsAttribute);
        for (int i = 0; windows.count && i < 10; i++) {
            [NSThread sleepForTimeInterval:0.1];
            windows = wifi_ax_children(cc, kAXWindowsAttribute);
        }
        if (windows.count) {
            *failure = strdup("Control Center is already open");
            return NULL;
        }
        BOOL direct = NO;
        AXUIElementRef item = bar ? wifi_menu_extra(bar, &direct) : NULL;
        if (!item) item = wifi_menu_extra(cc, &direct);
        if (!item) {
            *failure = strdup("Wi-Fi and Control Center menu bar items are unavailable");
            return NULL;
        }
        AXError result = ax_press(item);
        if (result != kAXErrorSuccess) {
            *failure = wifi_ax_error(@"open Wi-Fi menu", result);
            return NULL;
        }
        if (!direct) {
            AXUIElementRef tile = NULL;
            for (int i = 0; i < 12 && !tile; i++) {
                [NSThread sleepForTimeInterval:0.1];
                for (id window in wifi_ax_children(cc, kAXWindowsAttribute)) {
                    tile = wifi_ax_tile((__bridge AXUIElementRef)window, 8);
                    if (tile) break;
                }
            }
            result = tile ? wifi_ax_details(tile) : kAXErrorNoValue;
            if (result != kAXErrorSuccess) {
                ax_key(ccPID, 53, 0);
                *failure = wifi_ax_error(@"open Control Center Wi-Fi details", result);
                return NULL;
            }
        }
        NSString *target = ssid ? @(ssid) : nil;
        NSArray *previous = nil;
        for (int i = 0; i < 20; i++) {
            [NSThread sleepForTimeInterval:0.2];
            NSMutableDictionary *networks = [NSMutableDictionary dictionary];
            for (id window in wifi_ax_children(cc, kAXWindowsAttribute)) {
                wifi_ax_networks((__bridge AXUIElementRef)window, networks, 12);
            }
            NSArray *names = [networks.allKeys sortedArrayUsingSelector:@selector(localizedCaseInsensitiveCompare:)];
            if (!target && names.count && [names isEqualToArray:previous]) {
                for (NSString *name in names) {
                    int value = 0;
                    if (ax_int_value((__bridge AXUIElementRef)networks[name], &value) && value == 1) {
                        *current = strdup(name.UTF8String);
                        break;
                    }
                }
                ax_key(ccPID, 53, 0);
                return strdup([names componentsJoinedByString:@"\n"].UTF8String);
            }
            if (target && networks[target]) {
                AXUIElementRef network = (__bridge AXUIElementRef)networks[target];
                int value = 0;
                if (ax_int_value(network, &value) && value == 1) {
                    ax_key(ccPID, 53, 0);
                    return strdup("");
                }
                result = ax_press(network);
                [NSThread sleepForTimeInterval:0.3];
                ax_key(ccPID, 53, 0);
                if (result == kAXErrorSuccess) return strdup("");
                *failure = wifi_ax_error(@"select Wi-Fi network", result);
                return NULL;
            }
            previous = names;
        }
        ax_key(ccPID, 53, 0);
        *failure = strdup(target ? "network is absent from the Wi-Fi menu" : "no network rows found in the Wi-Fi menu");
        return NULL;
    }
}

int wifi_power(void) {
    @autoreleasepool {
        CWInterface *i = wifi_iface();
        return i ? i.powerOn : -1;
    }
}

int wifi_set_power(int on) {
    @autoreleasepool {
        CWInterface *i = wifi_iface();
        return i && [i setPower:on error:nil];
    }
}

// Private CoreWiFi: names are not redacted without Location, airportd supplies the saved password.
static const NSTimeInterval wifi_hotspot_recent = 30 * 24 * 3600;

static id cwf_open(void) {
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        dlopen("/System/Library/PrivateFrameworks/CoreWiFi.framework/CoreWiFi", RTLD_NOW);
    });
    Class c = NSClassFromString(@"CWFInterface");
    if (!c || !NSClassFromString(@"CWFScanParameters") || !NSClassFromString(@"CWFAssocParameters")) return nil;
    id i = [[c alloc] init];
    ((void (*)(id, SEL))objc_msgSend)(i, sel_registerName("activate"));
    return i;
}

static void cwf_close(id i) {
    ((void (*)(id, SEL))objc_msgSend)(i, sel_registerName("invalidate"));
}

static NSArray *cwf_scan(id i, NSString *ssid, BOOL cache, NSError **err) {
    id p = [[NSClassFromString(@"CWFScanParameters") alloc] init];
    ((void (*)(id, SEL, BOOL))objc_msgSend)(p, sel_registerName("setIncludeMatchingKnownNetworkProfiles:"), YES);
    if (cache) ((void (*)(id, SEL, BOOL))objc_msgSend)(p, sel_registerName("setCacheOnly:"), YES);
    else if (ssid) ((void (*)(id, SEL, id))objc_msgSend)(p, sel_registerName("setSSID:"), ssid);
    return ((id (*)(id, SEL, id, NSError **))objc_msgSend)(i, sel_registerName("performScanWithParameters:error:"), p, err);
}

static NSArray *cwf_known(id i) {
    return ((id (*)(id, SEL, id))objc_msgSend)(i, sel_registerName("knownNetworkProfilesWithProperties:"), nil);
}

static char *cwf_error(NSString *what, NSError *e) {
    return strdup([NSString stringWithFormat:@"%@: %@", what, e ? e.description : @"failed"].UTF8String);
}

int wifi_ssid(char **ssid) {
    @autoreleasepool {
        *ssid = NULL;
        if (wifi_requires_menu()) {
            NSString *name = wifi_iface().ssid;
            if (name.length) *ssid = strdup(name.UTF8String);
            return 1;
        }
        id i = cwf_open();
        if (!i) return 0;
        NSString *name = [i valueForKey:@"networkName"];
        cwf_close(i);
        if (name.length) *ssid = strdup(name.UTF8String);
        return 1;
    }
}

char *wifi_list(int fresh, char **err) {
    @autoreleasepool {
        *err = NULL;
        id i = cwf_open();
        if (!i) {
            *err = strdup("CoreWiFi: no CWFInterface");
            return NULL;
        }
        NSError *e = nil;
        NSArray *found = cwf_scan(i, nil, !fresh, &e);
        NSArray *known = cwf_known(i);
        cwf_close(i);
        if (!found) {
            *err = cwf_error(@"CoreWiFi scan", e);
            return NULL;
        }
        NSMutableSet *hotspots = [NSMutableSet set], *nets = [NSMutableSet set];
        for (id n in found) {
            id profile = [n valueForKey:@"matchingKnownNetworkProfile"];
            NSString *name = [n valueForKey:@"networkName"];
            if (!profile || !name.length) continue;
            [[[profile valueForKey:@"isPersonalHotspot"] boolValue] ? hotspots : nets addObject:name];
        }
        for (id profile in known) {
            NSString *name = [profile valueForKey:@"networkName"];
            NSDate *joined = [profile valueForKey:@"lastJoinedAt"];
            if (name.length && joined && [[profile valueForKey:@"isPersonalHotspot"] boolValue] && -joined.timeIntervalSinceNow < wifi_hotspot_recent)
                [hotspots addObject:name];
        }
        SEL order = @selector(localizedCaseInsensitiveCompare:);
        NSArray *all = [[hotspots.allObjects sortedArrayUsingSelector:order] arrayByAddingObjectsFromArray:[nets.allObjects sortedArrayUsingSelector:order]];
        return strdup([all componentsJoinedByString:@"\n"].UTF8String);
    }
}

char *wifi_join(const char *ssid, int recovery) {
    @autoreleasepool {
        NSString *name = @(ssid);
        id i = cwf_open();
        if (!i) return strdup("CoreWiFi: no CWFInterface");
        id profile = nil;
        for (id p in cwf_known(i)) {
            if ([[p valueForKey:@"networkName"] isEqual:name]) profile = p;
        }
        if (!profile) {
            cwf_close(i);
            return strdup("CoreWiFi: not a known network");
        }
        char *failure = NULL;
        int attempts = [[profile valueForKey:@"isPersonalHotspot"] boolValue] ? 2 : 4;
        for (int attempt = 0; attempt < attempts; attempt++) {
            NSError *e = nil;
            id best = nil;
            for (id n in cwf_scan(i, name, attempt == 0, &e)) {
                if ([[n valueForKey:@"networkName"] isEqual:name] && (!best || [[n valueForKey:@"RSSI"] integerValue] > [[best valueForKey:@"RSSI"] integerValue])) best = n;
            }
            free(failure);
            if (!best) {
                failure = e ? cwf_error(@"CoreWiFi scan", e) : strdup("CoreWiFi: not in range");
                continue;
            }
            id p = [[NSClassFromString(@"CWFAssocParameters") alloc] init];
            ((void (*)(id, SEL, id))objc_msgSend)(p, sel_registerName("setScanResult:"), best);
            ((void (*)(id, SEL, id))objc_msgSend)(p, sel_registerName("setKnownNetworkProfile:"), profile);
            if (recovery && !wifi_may_recover()) {
                cwf_close(i);
                return strdup("Wi-Fi changed during recovery");
            }
            e = nil;
            if (((BOOL (*)(id, SEL, id, NSError **))objc_msgSend)(i, sel_registerName("associateWithParameters:error:"), p, &e)) {
                cwf_close(i);
                return NULL;
            }
            failure = cwf_error(@"CoreWiFi associate", e);
        }
        cwf_close(i);
        return failure;
    }
}
