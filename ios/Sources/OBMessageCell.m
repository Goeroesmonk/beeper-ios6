#import "OBMessageCell.h"
#import "OBClient.h"
#import <QuartzCore/QuartzCore.h>

static const CGFloat kPad = 10, kMargin = 8, kNameH = 16, kReplyH = 18, kTimeH = 14;

static UIFont *BodyFont(void) { return [UIFont systemFontOfSize:15]; }

static BOOL HasPhoto(NSDictionary *m) {
    NSString *k = m[@"kind"];
    return [m[@"has_media"] boolValue] && ([k isEqualToString:@"image"] || [k isEqualToString:@"sticker"] || [k isEqualToString:@"video"]);
}

static NSString *DisplayText(NSDictionary *m) {
    NSString *k = m[@"kind"], *body = m[@"body"] ?: @"";
    if ([k isEqualToString:@"audio"]) return body.length ? [@"🎤 " stringByAppendingString:body] : @"🎤 Voice message (tap to play)";
    if ([k isEqualToString:@"file"]) return [NSString stringWithFormat:@"📎 %@ (tap to open)", body];
    if ([k isEqualToString:@"undecryptable"]) return [@"🔒 " stringByAppendingString:body];
    if ([k isEqualToString:@"deleted"]) return @"Message deleted";
    if ([k isEqualToString:@"emote"]) return [NSString stringWithFormat:@"* %@ %@", m[@"sender_name"], body];
    if ([m[@"edited"] boolValue]) return [body stringByAppendingString:@"  (edited)"];
    return body;
}

static CGSize PhotoSize(NSDictionary *m) {
    CGFloat w = [m[@"w"] floatValue], h = [m[@"h"] floatValue];
    CGFloat maxW = [m[@"kind"] isEqualToString:@"sticker"] ? 120 : 200, maxH = 240;
    if (w <= 0 || h <= 0) return CGSizeMake(maxW, maxW * 0.75);
    CGFloat s = MIN(maxW / w, maxH / h);
    return CGSizeMake(MAX(60, floor(w * s)), MAX(40, floor(h * s)));
}

static UIImage *BubbleImage(BOOL mine) {
    static UIImage *imgs[2];
    int i = mine ? 1 : 0;
    if (imgs[i]) return imgs[i];
    CGSize sz = CGSizeMake(40, 32);
    UIGraphicsBeginImageContextWithOptions(sz, NO, 0);
    CGContextRef ctx = UIGraphicsGetCurrentContext();
    UIColor *top = mine ? [UIColor colorWithRed:0.62 green:0.86 blue:1.0 alpha:1] : [UIColor colorWithWhite:0.97 alpha:1];
    UIColor *bottom = mine ? [UIColor colorWithRed:0.38 green:0.70 blue:0.98 alpha:1] : [UIColor colorWithWhite:0.86 alpha:1];
    UIBezierPath *path = [UIBezierPath bezierPathWithRoundedRect:CGRectMake(1, 1, sz.width - 2, sz.height - 3) cornerRadius:12];
    CGContextSaveGState(ctx);
    CGContextSetShadowWithColor(ctx, CGSizeMake(0, 1), 1, [UIColor colorWithWhite:0 alpha:0.25].CGColor);
    [bottom setFill];
    [path fill];
    CGContextRestoreGState(ctx);
    [path addClip];
    CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
    NSArray *colors = @[ (__bridge id)top.CGColor, (__bridge id)bottom.CGColor ];
    CGGradientRef g = CGGradientCreateWithColors(cs, (__bridge CFArrayRef)colors, NULL);
    CGContextDrawLinearGradient(ctx, g, CGPointMake(0, 0), CGPointMake(0, sz.height), 0);
    CGGradientRelease(g);
    CGColorSpaceRelease(cs);
    UIImage *img = UIGraphicsGetImageFromCurrentImageContext();
    UIGraphicsEndImageContext();
    imgs[i] = [img resizableImageWithCapInsets:UIEdgeInsetsMake(14, 14, 14, 14)];
    return imgs[i];
}

@interface OBMessageCell ()
@property (nonatomic, strong) UIImageView *bubble;
@property (nonatomic, strong) UILabel *nameLabel, *replyLabel, *bodyLabel, *timeLabel, *playLabel;
@property (nonatomic, strong, readwrite) UIImageView *photoView;
@end

@implementation OBMessageCell

- (id)initWithStyle:(UITableViewCellStyle)style reuseIdentifier:(NSString *)reuseIdentifier {
    if ((self = [super initWithStyle:style reuseIdentifier:reuseIdentifier])) {
        self.selectionStyle = UITableViewCellSelectionStyleNone;
        self.backgroundColor = [UIColor clearColor];
        _bubble = [[UIImageView alloc] init];
        [self.contentView addSubview:_bubble];
        _nameLabel = [self label:[UIFont boldSystemFontOfSize:12] color:[UIColor colorWithRed:0.1 green:0.35 blue:0.7 alpha:1]];
        _replyLabel = [self label:[UIFont italicSystemFontOfSize:12] color:[UIColor darkGrayColor]];
        _bodyLabel = [self label:BodyFont() color:[UIColor blackColor]];
        _bodyLabel.numberOfLines = 0;
        _timeLabel = [self label:[UIFont systemFontOfSize:10] color:[UIColor grayColor]];
        _photoView = [[UIImageView alloc] init];
        _photoView.contentMode = UIViewContentModeScaleAspectFill;
        _photoView.clipsToBounds = YES;
        _photoView.layer.cornerRadius = 8;
        _photoView.backgroundColor = [UIColor colorWithWhite:0.8 alpha:1];
        [self.contentView addSubview:_photoView];
        _playLabel = [self label:[UIFont boldSystemFontOfSize:36] color:[UIColor whiteColor]];
        _playLabel.text = @"▶";
        _playLabel.textAlignment = NSTextAlignmentCenter;
        _playLabel.shadowColor = [UIColor colorWithWhite:0 alpha:0.6];
        _playLabel.shadowOffset = CGSizeMake(0, 1);
    }
    return self;
}

- (UILabel *)label:(UIFont *)font color:(UIColor *)color {
    UILabel *l = [[UILabel alloc] init];
    l.font = font;
    l.textColor = color;
    l.backgroundColor = [UIColor clearColor];
    [self.contentView addSubview:l];
    return l;
}

+ (CGSize)textSize:(NSString *)text width:(CGFloat)width {
    if (!text.length) return CGSizeZero;
    CGSize s = [text sizeWithFont:BodyFont() constrainedToSize:CGSizeMake(width, 4000) lineBreakMode:NSLineBreakByWordWrapping];
    return CGSizeMake(ceil(s.width), ceil(s.height));
}

+ (CGFloat)heightForMessage:(NSDictionary *)msg showName:(BOOL)showName width:(CGFloat)width {
    CGFloat maxText = floor(width * 0.72) - 2 * kPad;
    CGFloat h = kPad;
    if (showName) h += kNameH;
    if ([msg[@"reply_to"] length]) h += kReplyH;
    if (HasPhoto(msg)) h += PhotoSize(msg).height + 4;
    NSString *text = DisplayText(msg);
    if (text.length) h += [self textSize:text width:maxText].height;
    h += kTimeH + kPad;
    return h + kMargin;
}

- (void)configureWithMessage:(NSDictionary *)msg showName:(BOOL)showName replyPreview:(NSString *)reply {
    self.eventID = msg[@"id"];
    BOOL mine = [msg[@"mine"] boolValue];
    CGFloat width = self.contentView.bounds.size.width;
    CGFloat maxText = floor(width * 0.72) - 2 * kPad;

    NSString *text = DisplayText(msg);
    CGSize textSize = [OBMessageCell textSize:text width:maxText];
    BOOL photo = HasPhoto(msg);
    CGSize photoSize = photo ? PhotoSize(msg) : CGSizeZero;

    self.nameLabel.hidden = !showName;
    self.nameLabel.text = msg[@"sender_name"];
    self.replyLabel.hidden = reply == nil && ![msg[@"reply_to"] length];
    self.replyLabel.text = [@"↩ " stringByAppendingString:reply ?: @"Reply"];
    self.bodyLabel.text = text;
    self.bodyLabel.textColor = [@[@"undecryptable", @"deleted", @"notice"] containsObject:msg[@"kind"]] ? [UIColor darkGrayColor] : [UIColor blackColor];
    self.timeLabel.text = OBFormatTime([msg[@"ts"] longLongValue], YES);
    self.timeLabel.textAlignment = mine ? NSTextAlignmentRight : NSTextAlignmentLeft;

    CGFloat contentW = MAX(textSize.width, photoSize.width);
    contentW = MAX(contentW, 70);
    if (showName) contentW = MAX(contentW, MIN(maxText, [msg[@"sender_name"] sizeWithFont:self.nameLabel.font].width));
    CGFloat bubbleW = contentW + 2 * kPad;
    CGFloat bubbleH = [OBMessageCell heightForMessage:msg showName:showName width:width] - kMargin;
    CGFloat x = mine ? width - bubbleW - 6 : 6;
    self.bubble.image = BubbleImage(mine);
    self.bubble.frame = CGRectMake(x, kMargin / 2, bubbleW, bubbleH);

    CGFloat y = kMargin / 2 + kPad, cx = x + kPad;
    if (showName) { self.nameLabel.frame = CGRectMake(cx, y - 2, contentW, kNameH); y += kNameH; }
    if (!self.replyLabel.hidden) { self.replyLabel.frame = CGRectMake(cx, y - 2, contentW, kReplyH); y += kReplyH; }

    self.photoView.hidden = !photo;
    self.playLabel.hidden = !(photo && [msg[@"kind"] isEqualToString:@"video"]);
    if (photo) {
        self.photoView.frame = CGRectMake(cx, y, photoSize.width, photoSize.height);
        self.playLabel.frame = self.photoView.frame;
        [self.contentView bringSubviewToFront:self.playLabel];
        y += photoSize.height + 4;
        self.photoView.image = [[OBClient shared] cachedImageForEvent:self.eventID thumbnail:YES];
        if (!self.photoView.image) {
            NSString *eid = self.eventID;
            BOOL isVideo = [msg[@"kind"] isEqualToString:@"video"];
            if (!isVideo) {
                [[OBClient shared] imageForEvent:eid thumbnail:YES completion:^(UIImage *image) {
                    if ([self.eventID isEqualToString:eid]) self.photoView.image = image;
                }];
            }
        }
    }
    self.bodyLabel.hidden = text.length == 0;
    self.bodyLabel.frame = CGRectMake(cx, y, textSize.width, textSize.height);
    y += textSize.height;
    self.timeLabel.frame = CGRectMake(cx, y + 2, contentW, kTimeH);
}

- (void)layoutSubviews {
    [super layoutSubviews];
}

@end
