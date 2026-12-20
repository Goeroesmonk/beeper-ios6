# OldBeep for iOS 6 — Theos build.
# Needs an SDK that still ships armv7 stubs (e.g. iPhoneOS9.3.sdk in $THEOS/sdks).
TARGET := iphone:clang:9.3:6.0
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
OldBeep_FRAMEWORKS = UIKit Foundation CoreGraphics QuartzCore Security MediaPlayer MobileCoreServices
OldBeep_CFLAGS = -fobjc-arc -ISources -Wno-deprecated-declarations

# QR scanning: drop the ZBar iPhone SDK into vendor/ZBarSDK (see README).
# Without it the app still builds; you just type the server and token in.
ifneq ($(wildcard vendor/ZBarSDK/libzbar.a),)
OldBeep_CFLAGS += -DOB_HAS_ZBAR -Ivendor/ZBarSDK/Headers
OldBeep_LDFLAGS += -Lvendor/ZBarSDK -lzbar -liconv
OldBeep_FRAMEWORKS += AVFoundation CoreMedia CoreVideo
endif

include $(THEOS_MAKE_PATH)/application.mk
