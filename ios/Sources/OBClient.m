#import "OBClient.h"
#import <Security/Security.h>
#import <CommonCrypto/CommonDigest.h>

NSString *const OBUpdateNotification = @"OBUpdateNotification";
NSString *const OBPairedNotification = @"OBPairedNotification";

static NSString *const kServerKey = @"OBServerURL";
static NSString *const kTokenService = @"com.oldbeep.app.token";

NSString *OBEscape(NSString *s) {
    if (!s) return @"";
    return (__bridge_transfer NSString *)CFURLCreateStringByAddingPercentEscapes(
        NULL, (__bridge CFStringRef)s, NULL, CFSTR("!*'();:@&=+$,/?%#[]"), kCFStringEncodingUTF8);
}

NSString *OBFormatTime(long long ms, BOOL withDate) {
    if (ms <= 0) return @"";
    static NSDateFormatter *timeFmt, *dayFmt;
    if (!timeFmt) {
        timeFmt = [[NSDateFormatter alloc] init];
        [timeFmt setTimeStyle:NSDateFormatterShortStyle];
        [timeFmt setDateStyle:NSDateFormatterNoStyle];
        dayFmt = [[NSDateFormatter alloc] init];
        [dayFmt setTimeStyle:NSDateFormatterNoStyle];
        [dayFmt setDateStyle:NSDateFormatterShortStyle];
    }
    NSDate *d = [NSDate dateWithTimeIntervalSince1970:ms / 1000.0];
    NSCalendar *cal = [NSCalendar currentCalendar];
    NSDateComponents *a = [cal components:NSYearCalendarUnit | NSMonthCalendarUnit | NSDayCalendarUnit fromDate:d];
    NSDateComponents *b = [cal components:NSYearCalendarUnit | NSMonthCalendarUnit | NSDayCalendarUnit fromDate:[NSDate date]];
    BOOL today = a.year == b.year && a.month == b.month && a.day == b.day;
    if (today) return [timeFmt stringFromDate:d];
    if (withDate) return [NSString stringWithFormat:@"%@ %@", [dayFmt stringFromDate:d], [timeFmt stringFromDate:d]];
    return [dayFmt stringFromDate:d];
}

#pragma mark - Keychain

static NSMutableDictionary *OBKeychainQuery(void) {
    return [@{ (__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
               (__bridge id)kSecAttrService: kTokenService,
               (__bridge id)kSecAttrAccount: @"api" } mutableCopy];
}

// Jailbreak installs signed without a keychain entitlement can't use the
// keychain, so the token also lives in the app's own (sandboxed) defaults.
static NSString *const kTokenDefaultsKey = @"OBToken";

static NSString *OBKeychainGet(void) {
    NSMutableDictionary *q = OBKeychainQuery();
    q[(__bridge id)kSecReturnData] = @YES;
    q[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;
    CFTypeRef result = NULL;
    if (SecItemCopyMatching((__bridge CFDictionaryRef)q, &result) == errSecSuccess && result) {
        NSData *data = (__bridge_transfer NSData *)result;
        NSString *token = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
        if (token.length) return token;
    }
    return [[NSUserDefaults standardUserDefaults] stringForKey:kTokenDefaultsKey];
}

static void OBKeychainSet(NSString *value) {
    NSUserDefaults *defaults = [NSUserDefaults standardUserDefaults];
    NSMutableDictionary *q = OBKeychainQuery();
    SecItemDelete((__bridge CFDictionaryRef)q);
    if (!value) {
        [defaults removeObjectForKey:kTokenDefaultsKey];
        [defaults synchronize];
        return;
    }
    q[(__bridge id)kSecValueData] = [value dataUsingEncoding:NSUTF8StringEncoding];
    q[(__bridge id)kSecAttrAccessible] = (__bridge id)kSecAttrAccessibleAfterFirstUnlock;
    OSStatus st = SecItemAdd((__bridge CFDictionaryRef)q, NULL);
    if (st == errSecSuccess) {
        [defaults removeObjectForKey:kTokenDefaultsKey];
    } else {
        NSLog(@"OldBeep: keychain unavailable (%d), saving token in app settings", (int)st);
        [defaults setObject:value forKey:kTokenDefaultsKey];
    }
    [defaults synchronize];
}

#pragma mark -

@interface OBClient ()
@property (nonatomic, copy, readwrite) NSString *baseURL;
@property (nonatomic, copy) NSString *token;
@property (nonatomic, strong) NSOperationQueue *queue;
@property (nonatomic, strong) NSOperationQueue *pollQueue;
@property (nonatomic, strong) NSCache *imageCache;
@property (nonatomic) long long seq;
@property (nonatomic) BOOL polling;
@property (nonatomic) NSUInteger pollGeneration;
@end

@implementation OBClient

+ (OBClient *)shared {
    static OBClient *c;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ c = [[OBClient alloc] init]; });
    return c;
}

- (id)init {
    if ((self = [super init])) {
        _queue = [[NSOperationQueue alloc] init];
        _queue.maxConcurrentOperationCount = 3;
        _pollQueue = [[NSOperationQueue alloc] init];
        _pollQueue.maxConcurrentOperationCount = 1;
        _imageCache = [[NSCache alloc] init];
        _imageCache.countLimit = 120;
        _baseURL = [[NSUserDefaults standardUserDefaults] stringForKey:kServerKey];
        _token = OBKeychainGet();
    }
    return self;
}

- (BOOL)isPaired { return self.baseURL.length && self.token.length; }

- (BOOL)pairWithLink:(NSString *)link completion:(OBJSONBlock)completion {
    NSURL *url = [NSURL URLWithString:[link stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]]];
    if (![[url.scheme lowercaseString] isEqualToString:@"oldbeep"]) return NO;
    NSString *server = nil, *token = nil;
    for (NSString *pair in [url.query componentsSeparatedByString:@"&"]) {
        NSRange eq = [pair rangeOfString:@"="];
        if (eq.location == NSNotFound) continue;
        NSString *k = [pair substringToIndex:eq.location];
        NSString *v = [[[pair substringFromIndex:eq.location + 1] stringByReplacingOccurrencesOfString:@"+" withString:@" "]
                       stringByReplacingPercentEscapesUsingEncoding:NSUTF8StringEncoding];
        if ([k isEqualToString:@"u"]) server = v;
        else if ([k isEqualToString:@"t"]) token = v;
    }
    if (!server.length || !token.length) return NO;
    [self pairWithServer:server token:token completion:completion];
    return YES;
}

- (void)pairWithServer:(NSString *)server token:(NSString *)token completion:(OBJSONBlock)completion {
    while ([server hasSuffix:@"/"]) server = [server substringToIndex:server.length - 1];
    if (![server hasPrefix:@"http://"] && ![server hasPrefix:@"https://"]) server = [@"https://" stringByAppendingString:server];
    NSString *oldBase = self.baseURL, *oldToken = self.token;
    self.baseURL = server;
    self.token = token;
    [self status:^(id json, NSError *error) {
        if (error) {
            self.baseURL = oldBase;
            self.token = oldToken;
        } else {
            [[NSUserDefaults standardUserDefaults] setObject:server forKey:kServerKey];
            [[NSUserDefaults standardUserDefaults] synchronize];
            OBKeychainSet(token);
            self.seq = 0;
            [[NSNotificationCenter defaultCenter] postNotificationName:OBPairedNotification object:self];
            [self startPolling];
        }
        if (completion) completion(json, error);
    }];
}

- (void)unpair {
    [self stopPolling];
    self.baseURL = nil;
    self.token = nil;
    [[NSUserDefaults standardUserDefaults] removeObjectForKey:kServerKey];
    OBKeychainSet(nil);
}

#pragma mark - HTTP

- (NSMutableURLRequest *)requestFor:(NSString *)path method:(NSString *)method timeout:(NSTimeInterval)timeout {
    NSURL *url = [NSURL URLWithString:[self.baseURL stringByAppendingString:path]];
    NSMutableURLRequest *req = [NSMutableURLRequest requestWithURL:url cachePolicy:NSURLRequestReloadIgnoringLocalCacheData timeoutInterval:timeout];
    req.HTTPMethod = method;
    [req setValue:[@"Bearer " stringByAppendingString:self.token ?: @""] forHTTPHeaderField:@"Authorization"];
    return req;
}

- (void)send:(NSURLRequest *)req queue:(NSOperationQueue *)queue completion:(OBJSONBlock)completion {
    [NSURLConnection sendAsynchronousRequest:req queue:queue completionHandler:^(NSURLResponse *resp, NSData *data, NSError *error) {
        id json = nil;
        if (!error && data.length) {
            json = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
        }
        NSInteger code = [resp isKindOfClass:[NSHTTPURLResponse class]] ? [(NSHTTPURLResponse *)resp statusCode] : 0;
        if (!error && (code < 200 || code >= 300)) {
            NSString *msg = [json isKindOfClass:[NSDictionary class]] ? json[@"error"] : nil;
            if (code == 401) msg = @"The server rejected the pairing token. Scan the QR code again.";
            error = [NSError errorWithDomain:@"OldBeep" code:code
                                    userInfo:@{ NSLocalizedDescriptionKey: msg ?: [NSString stringWithFormat:@"Server error %ld", (long)code] }];
        }
        dispatch_async(dispatch_get_main_queue(), ^{
            if (completion) completion(json, error);
        });
    }];
}

- (void)get:(NSString *)path completion:(OBJSONBlock)completion {
    [self send:[self requestFor:path method:@"GET" timeout:30] queue:self.queue completion:completion];
}

- (void)postJSON:(NSString *)path body:(NSDictionary *)body completion:(OBJSONBlock)completion {
    NSMutableURLRequest *req = [self requestFor:path method:@"POST" timeout:30];
    [req setValue:@"application/json" forHTTPHeaderField:@"Content-Type"];
    req.HTTPBody = [NSJSONSerialization dataWithJSONObject:body ?: @{} options:0 error:NULL];
    [self send:req queue:self.queue completion:completion];
}

#pragma mark - API

- (void)status:(OBJSONBlock)completion { [self get:@"/api/status" completion:completion]; }

- (void)chats:(OBJSONBlock)completion {
    [self get:@"/api/chats?limit=200" completion:^(id json, NSError *error) {
        if (!error && self.seq == 0) self.seq = [json[@"seq"] longLongValue];
        if (completion) completion(json, error);
    }];
}

- (void)messagesInRoom:(NSString *)roomID before:(long long)beforeTS completion:(OBJSONBlock)completion {
    [self get:[NSString stringWithFormat:@"/api/chats/%@/messages?limit=40&before=%lld", OBEscape(roomID), beforeTS] completion:completion];
}

- (void)sendText:(NSString *)text toRoom:(NSString *)roomID replyTo:(NSString *)replyTo completion:(OBJSONBlock)completion {
    NSMutableDictionary *body = [@{ @"text": text } mutableCopy];
    if (replyTo.length) body[@"reply_to"] = replyTo;
    [self postJSON:[NSString stringWithFormat:@"/api/chats/%@/send", OBEscape(roomID)] body:body completion:completion];
}

- (void)sendImage:(UIImage *)image toRoom:(NSString *)roomID completion:(OBJSONBlock)completion {
    // Downscale to keep uploads small on 3G.
    CGFloat maxSide = 1280;
    CGSize sz = image.size;
    if (sz.width > maxSide || sz.height > maxSide) {
        CGFloat scale = maxSide / MAX(sz.width, sz.height);
        sz = CGSizeMake(floor(sz.width * scale), floor(sz.height * scale));
    }
    UIGraphicsBeginImageContextWithOptions(sz, YES, 1);
    [image drawInRect:CGRectMake(0, 0, sz.width, sz.height)];
    UIImage *scaled = UIGraphicsGetImageFromCurrentImageContext();
    UIGraphicsEndImageContext();
    NSData *jpeg = UIImageJPEGRepresentation(scaled, 0.8);

    NSMutableURLRequest *req = [self requestFor:[NSString stringWithFormat:@"/api/chats/%@/image", OBEscape(roomID)] method:@"POST" timeout:120];
    [req setValue:@"image/jpeg" forHTTPHeaderField:@"Content-Type"];
    req.HTTPBody = jpeg;
    [self send:req queue:self.queue completion:completion];
}

- (void)markRead:(NSString *)roomID {
    [self postJSON:[NSString stringWithFormat:@"/api/chats/%@/read", OBEscape(roomID)] body:@{} completion:nil];
}

#pragma mark - Long polling

- (void)startPolling {
    if (!self.isPaired || self.polling) return;
    self.polling = YES;
    self.pollGeneration++;
    [self pollOnce:self.pollGeneration];
}

- (void)stopPolling {
    self.polling = NO;
    self.pollGeneration++;
}

- (void)pollOnce:(NSUInteger)generation {
    if (!self.polling || generation != self.pollGeneration) return;
    NSString *path = [NSString stringWithFormat:@"/api/poll?since=%lld&timeout=25", self.seq];
    NSURLRequest *req = [self requestFor:path method:@"GET" timeout:45];
    [UIApplication sharedApplication].networkActivityIndicatorVisible = NO;
    [self send:req queue:self.pollQueue completion:^(id json, NSError *error) {
        if (generation != self.pollGeneration) return;
        if (error) {
            dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(5 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
                [self pollOnce:generation];
            });
            return;
        }
        long long newSeq = [json[@"seq"] longLongValue];
        NSArray *chats = json[@"chats"] ?: @[];
        NSArray *messages = json[@"messages"] ?: @[];
        BOOL first = self.seq == 0;
        self.seq = MAX(self.seq, newSeq);
        if (!first && (chats.count || messages.count)) {
            [[NSNotificationCenter defaultCenter] postNotificationName:OBUpdateNotification object:self
                                                              userInfo:@{ @"chats": chats, @"messages": messages }];
        }
        [self pollOnce:generation];
    }];
}

#pragma mark - Media

- (NSURL *)mediaURLForEvent:(NSString *)eventID thumbnail:(BOOL)thumb {
    NSString *s = [NSString stringWithFormat:@"%@/api/media/%@?thumb=%d&max=%d&token=%@", self.baseURL, OBEscape(eventID), thumb ? 1 : 0,
                   (int)(320 * [UIScreen mainScreen].scale), OBEscape(self.token)];
    return [NSURL URLWithString:s];
}

- (NSString *)cacheKey:(NSString *)eventID thumb:(BOOL)thumb {
    return [NSString stringWithFormat:@"%@|%d", eventID, thumb];
}

- (NSString *)diskPath:(NSString *)key {
    NSString *dir = [NSSearchPathForDirectoriesInDomains(NSCachesDirectory, NSUserDomainMask, YES)[0] stringByAppendingPathComponent:@"media"];
    [[NSFileManager defaultManager] createDirectoryAtPath:dir withIntermediateDirectories:YES attributes:nil error:NULL];
    NSData *raw = [key dataUsingEncoding:NSUTF8StringEncoding];
    unsigned char digest[CC_SHA1_DIGEST_LENGTH];
    CC_SHA1(raw.bytes, (CC_LONG)raw.length, digest);
    NSMutableString *safe = [NSMutableString stringWithCapacity:CC_SHA1_DIGEST_LENGTH * 2];
    for (int i = 0; i < CC_SHA1_DIGEST_LENGTH; i++) [safe appendFormat:@"%02x", digest[i]];
    return [dir stringByAppendingPathComponent:safe];
}

- (UIImage *)cachedImageForEvent:(NSString *)eventID thumbnail:(BOOL)thumb {
    NSString *key = [self cacheKey:eventID thumb:thumb];
    UIImage *img = [self.imageCache objectForKey:key];
    if (img) return img;
    NSData *data = [NSData dataWithContentsOfFile:[self diskPath:key]];
    if (data) {
        img = [UIImage imageWithData:data scale:[UIScreen mainScreen].scale];
        if (img) [self.imageCache setObject:img forKey:key];
    }
    return img;
}

- (void)imageForEvent:(NSString *)eventID thumbnail:(BOOL)thumb completion:(OBImageBlock)completion {
    UIImage *cached = [self cachedImageForEvent:eventID thumbnail:thumb];
    if (cached) { completion(cached); return; }
    NSString *key = [self cacheKey:eventID thumb:thumb];
    NSURLRequest *req = [NSURLRequest requestWithURL:[self mediaURLForEvent:eventID thumbnail:thumb]
                                         cachePolicy:NSURLRequestReturnCacheDataElseLoad timeoutInterval:60];
    [NSURLConnection sendAsynchronousRequest:req queue:self.queue completionHandler:^(NSURLResponse *resp, NSData *data, NSError *error) {
        UIImage *img = (!error && data.length) ? [UIImage imageWithData:data scale:[UIScreen mainScreen].scale] : nil;
        if (img) {
            [data writeToFile:[self diskPath:key] atomically:YES];
            [self.imageCache setObject:img forKey:key];
        }
        dispatch_async(dispatch_get_main_queue(), ^{ completion(img); });
    }];
}

@end
