#import <UIKit/UIKit.h>

// Chat bubble cell. Bubble images are drawn in code so the app needs no
// image assets. Layout is frame-based (fast on an iPhone 3GS/4).
@interface OBMessageCell : UITableViewCell

@property (nonatomic, strong, readonly) UIImageView *photoView;
@property (nonatomic, copy) NSString *eventID;

+ (CGFloat)heightForMessage:(NSDictionary *)msg showName:(BOOL)showName width:(CGFloat)width;
- (void)configureWithMessage:(NSDictionary *)msg showName:(BOOL)showName replyPreview:(NSString *)reply;

@end
