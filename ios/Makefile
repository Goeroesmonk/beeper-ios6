# OldBeep for iOS 6 — Theos build.
# Needs an SDK that still ships armv7 stubs (e.g. iPhoneOS9.3.sdk in $THEOS/sdks).
TARGET := iphone:clang:9.3:6.0
ARCHS := armv7 armv7s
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
