#import <UIKit/UIKit.h>

// Posted on the main thread whenever the long-poll returns changes.
// userInfo: @"chats" => NSArray of chat dicts, @"messages" => NSArray of message dicts.
extern NSString *const OBUpdateNotification;
extern NSString *const OBPairedNotification;

typedef void (^OBJSONBlock)(id json, NSError *error);
typedef void (^OBImageBlock)(UIImage *image);

@interface OBClient : NSObject

+ (OBClient *)shared;

@property (nonatomic, copy, readonly) NSString *baseURL;
@property (nonatomic, readonly) BOOL isPaired;

// Accepts oldbeep://pair?u=<server>&t=<token> (what the QR code contains).
- (BOOL)pairWithLink:(NSString *)link completion:(OBJSONBlock)completion;
- (void)pairWithServer:(NSString *)server token:(NSString *)token completion:(OBJSONBlock)completion;
- (void)unpair;

- (void)startPolling;
- (void)stopPolling;

- (void)status:(OBJSONBlock)completion;
- (void)chats:(OBJSONBlock)completion;
- (void)messagesInRoom:(NSString *)roomID before:(long long)beforeTS completion:(OBJSONBlock)completion;
- (void)sendText:(NSString *)text toRoom:(NSString *)roomID replyTo:(NSString *)replyTo completion:(OBJSONBlock)completion;
- (void)sendImage:(UIImage *)image toRoom:(NSString *)roomID completion:(OBJSONBlock)completion;
- (void)markRead:(NSString *)roomID;

- (NSURL *)mediaURLForEvent:(NSString *)eventID thumbnail:(BOOL)thumb;
- (void)imageForEvent:(NSString *)eventID thumbnail:(BOOL)thumb completion:(OBImageBlock)completion;
- (UIImage *)cachedImageForEvent:(NSString *)eventID thumbnail:(BOOL)thumb;

@end

NSString *OBEscape(NSString *s);
NSString *OBFormatTime(long long ms, BOOL withDate);
