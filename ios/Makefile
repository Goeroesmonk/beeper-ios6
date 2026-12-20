# OldBeep for iOS 6 — Theos build.
# Needs an SDK that still ships armv7 stubs: iPhoneOS10.3.sdk (the last one)
# in $THEOS/sdks. The 9.3 SDK doesn't link with current ld64 (liblaunch error).
TARGET := iphone:clang:10.3:6.0
# The ZBar SDK (QR scanner) only ships armv6/armv7 slices, so build armv7
# alone when it's present; armv7 runs on every iOS 6 device.
ifneq ($(wildcard vendor/ZBarSDK/libzbar.a),)
ARCHS := armv7
else
ARCHS := armv7 armv7s
endif
INSTALL_TARGET_PROCESSES = OldBeep

include $(THEOS)/makefiles/common.mk

APPLICATION_NAME = OldBeep
OldBeep_FILES = $(wildcard Sources/*.m)
OldBeep_FRAMEWORKS = UIKit Foundation CoreGraphics QuartzCore Security MediaPlayer
OldBeep_CFLAGS = -fobjc-arc -ISources -Wno-deprecated-declarations

# QR scanning: drop the ZBar iPhone SDK into vendor/ZBarSDK (see README).
# Without it the app still builds; you just type the server and token in.
ifneq ($(wildcard vendor/ZBarSDK/libzbar.a),)
OldBeep_CFLAGS += -DOB_HAS_ZBAR -Ivendor/ZBarSDK/Headers
OldBeep_LDFLAGS += -Lvendor/ZBarSDK -lzbar -liconv
# libzbar (2011) uses _objc_empty_vtable: iOS 6 has it, but the 10.3 SDK stubs
# do not list it, so let dyld resolve it on the device.
OldBeep_LDFLAGS += -Wl,-U,__objc_empty_vtable
OldBeep_FRAMEWORKS += AVFoundation CoreMedia CoreVideo
endif

include $(THEOS_MAKE_PATH)/application.mk
