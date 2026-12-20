#import "OBChatViewController.h"
#import "OBMessageCell.h"
#import "OBImageViewController.h"
#import "OBClient.h"
#import <MediaPlayer/MediaPlayer.h>
#import <MobileCoreServices/MobileCoreServices.h>
#import <QuartzCore/QuartzCore.h>

static const CGFloat kBarH = 44;

@interface OBChatViewController () <UITableViewDataSource, UITableViewDelegate, UITextFieldDelegate,
                                    UIActionSheetDelegate, UIImagePickerControllerDelegate, UINavigationControllerDelegate>
@property (nonatomic, copy) NSDictionary *chat;
@property (nonatomic, copy) NSString *roomID;
@property (nonatomic, strong) NSMutableArray *messages;
@property (nonatomic, strong) UITableView *tableView;
@property (nonatomic, strong) UIToolbar *bar;
@property (nonatomic, strong) UITextField *input;
@property (nonatomic, strong) UIButton *loadMoreButton;
@property (nonatomic, copy) NSString *replyTo;
@property (nonatomic, strong) NSDictionary *actionMessage;
@property (nonatomic) BOOL loading, hasMore, groupChat;
@end

@implementation OBChatViewController

- (id)initWithChat:(NSDictionary *)chat {
    if ((self = [super init])) {
        _chat = [chat copy];
        _roomID = [chat[@"id"] copy];
        _messages = [NSMutableArray array];
        _hasMore = YES;
        self.title = [chat[@"name"] length] ? chat[@"name"] : @"Chat";
        self.hidesBottomBarWhenPushed = YES;
    }
    return self;
}

- (void)loadView {
    UIView *root = [[UIView alloc] initWithFrame:[UIScreen mainScreen].applicationFrame];
    root.backgroundColor = [UIColor colorWithRed:0.86 green:0.89 blue:0.93 alpha:1];
    CGRect b = root.bounds;

    self.tableView = [[UITableView alloc] initWithFrame:CGRectMake(0, 0, b.size.width, b.size.height - kBarH) style:UITableViewStylePlain];
    self.tableView.autoresizingMask = UIViewAutoresizingFlexibleWidth | UIViewAutoresizingFlexibleHeight;
    self.tableView.separatorStyle = UITableViewCellSeparatorStyleNone;
    self.tableView.backgroundColor = [UIColor clearColor];
    self.tableView.dataSource = self;
    self.tableView.delegate = self;
    [root addSubview:self.tableView];

    self.loadMoreButton = [UIButton buttonWithType:UIButtonTypeRoundedRect];
    self.loadMoreButton.frame = CGRectMake(0, 0, b.size.width, 40);
    [self.loadMoreButton setTitle:@"Load earlier messages" forState:UIControlStateNormal];
    [self.loadMoreButton addTarget:self action:@selector(loadOlder) forControlEvents:UIControlEventTouchUpInside];

    UITapGestureRecognizer *tap = [[UITapGestureRecognizer alloc] initWithTarget:self action:@selector(tableTapped:)];
    tap.cancelsTouchesInView = NO;
    [self.tableView addGestureRecognizer:tap];
    UILongPressGestureRecognizer *press = [[UILongPressGestureRecognizer alloc] initWithTarget:self action:@selector(tablePressed:)];
    [self.tableView addGestureRecognizer:press];

    self.bar = [[UIToolbar alloc] initWithFrame:CGRectMake(0, b.size.height - kBarH, b.size.width, kBarH)];
    self.bar.autoresizingMask = UIViewAutoresizingFlexibleWidth | UIViewAutoresizingFlexibleTopMargin;
    self.input = [[UITextField alloc] initWithFrame:CGRectMake(0, 0, b.size.width - 120, 31)];
    self.input.borderStyle = UITextBorderStyleRoundedRect;
    self.input.placeholder = @"Message";
    self.input.returnKeyType = UIReturnKeySend;
    self.input.enablesReturnKeyAutomatically = YES;
    self.input.delegate = self;
    self.input.font = [UIFont systemFontOfSize:15];
    UIBarButtonItem *camera = [[UIBarButtonItem alloc] initWithBarButtonSystemItem:UIBarButtonSystemItemCamera target:self action:@selector(pickPhoto)];
    UIBarButtonItem *field = [[UIBarButtonItem alloc] initWithCustomView:self.input];
    UIBarButtonItem *send = [[UIBarButtonItem alloc] initWithTitle:@"Send" style:UIBarButtonItemStyleDone target:self action:@selector(sendTapped)];
    self.bar.items = @[ camera, field, send ];
    [root addSubview:self.bar];
    self.view = root;
}

- (void)viewDidLoad {
    [super viewDidLoad];
    NSNotificationCenter *nc = [NSNotificationCenter defaultCenter];
    [nc addObserver:self selector:@selector(onUpdate:) name:OBUpdateNotification object:nil];
    [nc addObserver:self selector:@selector(keyboardWillChange:) name:UIKeyboardWillShowNotification object:nil];
    [nc addObserver:self selector:@selector(keyboardWillChange:) name:UIKeyboardWillHideNotification object:nil];
    [self loadInitial];
}

- (void)dealloc { [[NSNotificationCenter defaultCenter] removeObserver:self]; }

- (void)viewDidAppear:(BOOL)animated {
    [super viewDidAppear:animated];
    [[OBClient shared] markRead:self.roomID];
}

#pragma mark - Loading

- (void)loadInitial {
    self.loading = YES;
    [[OBClient shared] messagesInRoom:self.roomID before:0 completion:^(id json, NSError *error) {
        self.loading = NO;
        if (error) {
            [[[UIAlertView alloc] initWithTitle:@"Couldn't load messages" message:error.localizedDescription delegate:nil
                              cancelButtonTitle:@"OK" otherButtonTitles:nil] show];
            return;
        }
        [self mergeMessages:json[@"messages"]];
        self.hasMore = [json[@"more"] boolValue];
        [self reloadKeepingBottom:YES];
    }];
}

- (void)loadOlder {
    if (self.loading || !self.messages.count) return;
    self.loading = YES;
    [self.loadMoreButton setTitle:@"Loading…" forState:UIControlStateNormal];
    long long oldest = [self.messages[0][@"ts"] longLongValue];
    CGFloat oldHeight = self.tableView.contentSize.height, oldOffset = self.tableView.contentOffset.y;
    [[OBClient shared] messagesInRoom:self.roomID before:oldest completion:^(id json, NSError *error) {
        self.loading = NO;
        [self.loadMoreButton setTitle:@"Load earlier messages" forState:UIControlStateNormal];
        if (error) return;
        NSArray *older = json[@"messages"];
        self.hasMore = [json[@"more"] boolValue] && older.count > 0;
        [self mergeMessages:older];
        [self reloadKeepingBottom:NO];
        // Keep the user's place after prepending.
        CGFloat delta = self.tableView.contentSize.height - oldHeight;
        self.tableView.contentOffset = CGPointMake(0, oldOffset + delta);
    }];
}

- (void)mergeMessages:(NSArray *)incoming {
    for (NSDictionary *m in incoming) {
        if (![m[@"room"] isEqualToString:self.roomID]) continue;
        NSUInteger idx = [self indexOfEvent:m[@"id"]];
        if (idx != NSNotFound) [self.messages replaceObjectAtIndex:idx withObject:m];
        else [self.messages addObject:m];
    }
    [self.messages sortUsingComparator:^NSComparisonResult(NSDictionary *a, NSDictionary *b) {
        long long x = [a[@"ts"] longLongValue], y = [b[@"ts"] longLongValue];
        return x < y ? NSOrderedAscending : (x > y ? NSOrderedDescending : NSOrderedSame);
    }];
    NSMutableSet *senders = [NSMutableSet set];
    for (NSDictionary *m in self.messages) if (![m[@"mine"] boolValue]) [senders addObject:m[@"sender"] ?: @""];
    self.groupChat = senders.count > 1;
}

- (NSUInteger)indexOfEvent:(NSString *)eventID {
    return [self.messages indexOfObjectPassingTest:^BOOL(NSDictionary *m, NSUInteger i, BOOL *stop) {
        return [m[@"id"] isEqualToString:eventID];
    }];
}

- (void)reloadKeepingBottom:(BOOL)scrollToBottom {
    self.tableView.tableHeaderView = self.hasMore && self.messages.count ? self.loadMoreButton : nil;
    [self.tableView reloadData];
    if (scrollToBottom && self.messages.count) {
        [self.tableView scrollToRowAtIndexPath:[NSIndexPath indexPathForRow:self.messages.count - 1 inSection:0]
                              atScrollPosition:UITableViewScrollPositionBottom animated:NO];
    }
}

- (BOOL)isNearBottom {
    UIScrollView *s = self.tableView;
    return s.contentOffset.y + s.bounds.size.height >= s.contentSize.height - 120;
}

- (void)onUpdate:(NSNotification *)note {
    NSMutableArray *mine = [NSMutableArray array];
    for (NSDictionary *m in note.userInfo[@"messages"]) if ([m[@"room"] isEqualToString:self.roomID]) [mine addObject:m];
    if (!mine.count) return;
    BOOL atBottom = [self isNearBottom];
    [self mergeMessages:mine];
    [self reloadKeepingBottom:atBottom];
    if (self.isViewLoaded && self.view.window) [[OBClient shared] markRead:self.roomID];
}

#pragma mark - Table

- (NSInteger)tableView:(UITableView *)tableView numberOfRowsInSection:(NSInteger)section { return self.messages.count; }

- (BOOL)showNameAt:(NSInteger)row {
    NSDictionary *m = self.messages[row];
    if (!self.groupChat || [m[@"mine"] boolValue]) return NO;
    if (row == 0) return YES;
    return ![self.messages[row - 1][@"sender"] isEqualToString:m[@"sender"]];
}

- (NSString *)replyPreviewFor:(NSDictionary *)m {
    NSString *rid = m[@"reply_to"];
    if (!rid.length) return nil;
    NSUInteger idx = [self indexOfEvent:rid];
    if (idx == NSNotFound) return nil;
    NSDictionary *r = self.messages[idx];
    NSString *body = [r[@"body"] length] ? r[@"body"] : r[@"kind"];
    return [NSString stringWithFormat:@"%@: %@", r[@"sender_name"], body];
}

- (CGFloat)tableView:(UITableView *)tableView heightForRowAtIndexPath:(NSIndexPath *)indexPath {
    return [OBMessageCell heightForMessage:self.messages[indexPath.row] showName:[self showNameAt:indexPath.row] width:tableView.bounds.size.width];
}

- (UITableViewCell *)tableView:(UITableView *)tableView cellForRowAtIndexPath:(NSIndexPath *)indexPath {
    OBMessageCell *cell = [tableView dequeueReusableCellWithIdentifier:@"msg"];
    if (!cell) cell = [[OBMessageCell alloc] initWithStyle:UITableViewCellStyleDefault reuseIdentifier:@"msg"];
    cell.contentView.frame = CGRectMake(0, 0, tableView.bounds.size.width, cell.contentView.frame.size.height);
    NSDictionary *m = self.messages[indexPath.row];
    [cell configureWithMessage:m showName:[self showNameAt:indexPath.row] replyPreview:[self replyPreviewFor:m]];
    return cell;
}

- (void)scrollViewWillBeginDragging:(UIScrollView *)scrollView {
    [self.input resignFirstResponder];
}

- (void)scrollViewDidScroll:(UIScrollView *)scrollView {
    if (scrollView.contentOffset.y < 20 && self.hasMore && !self.loading && self.messages.count && scrollView.isDragging) {
        [self loadOlder];
    }
}

- (NSDictionary *)messageAtPoint:(CGPoint)p {
    NSIndexPath *ip = [self.tableView indexPathForRowAtPoint:p];
    return ip ? self.messages[ip.row] : nil;
}

- (void)tableTapped:(UITapGestureRecognizer *)tap {
    NSDictionary *m = [self messageAtPoint:[tap locationInView:self.tableView]];
    if (!m || ![m[@"has_media"] boolValue]) return;
    NSString *kind = m[@"kind"];
    if ([kind isEqualToString:@"image"] || [kind isEqualToString:@"sticker"]) {
        OBImageViewController *vc = [[OBImageViewController alloc] initWithEventID:m[@"id"]];
        [self presentViewController:[[UINavigationController alloc] initWithRootViewController:vc] animated:YES completion:nil];
    } else if ([kind isEqualToString:@"video"] || [kind isEqualToString:@"audio"]) {
        MPMoviePlayerViewController *player = [[MPMoviePlayerViewController alloc]
            initWithContentURL:[[OBClient shared] mediaURLForEvent:m[@"id"] thumbnail:NO]];
        [self presentMoviePlayerViewControllerAnimated:player];
    } else if ([kind isEqualToString:@"file"]) {
        [[UIApplication sharedApplication] openURL:[[OBClient shared] mediaURLForEvent:m[@"id"] thumbnail:NO]];
    }
}

- (void)tablePressed:(UILongPressGestureRecognizer *)press {
    if (press.state != UIGestureRecognizerStateBegan) return;
    NSDictionary *m = [self messageAtPoint:[press locationInView:self.tableView]];
    if (!m) return;
    self.actionMessage = m;
    UIActionSheet *sheet = [[UIActionSheet alloc] initWithTitle:nil delegate:self cancelButtonTitle:@"Cancel"
                                         destructiveButtonTitle:nil otherButtonTitles:@"Reply", @"Copy", nil];
    [sheet showInView:self.view];
}

- (void)actionSheet:(UIActionSheet *)sheet clickedButtonAtIndex:(NSInteger)index {
    if (sheet.tag == 7) {
        [self photoSheetClicked:index];
        return;
    }
    NSDictionary *m = self.actionMessage;
    if (index == 0) {
        self.replyTo = m[@"id"];
        self.input.placeholder = [NSString stringWithFormat:@"Reply to %@", m[@"sender_name"]];
        [self.input becomeFirstResponder];
    } else if (index == 1) {
        [UIPasteboard generalPasteboard].string = m[@"body"] ?: @"";
    }
}

#pragma mark - Sending

- (BOOL)textFieldShouldReturn:(UITextField *)textField {
    [self sendTapped];
    return NO;
}

- (void)sendTapped {
    NSString *text = [self.input.text stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
    if (!text.length) return;
    self.input.text = @"";
    NSString *reply = self.replyTo;
    self.replyTo = nil;
    self.input.placeholder = @"Message";

    // Show it right away; the server's echo replaces it when it arrives.
    NSString *tempID = [NSString stringWithFormat:@"local-%f", [NSDate timeIntervalSinceReferenceDate]];
    NSDictionary *pending = @{ @"id": tempID, @"room": self.roomID, @"mine": @YES, @"kind": @"text", @"body": text,
                               @"sender": @"", @"sender_name": @"", @"ts": @((long long)([[NSDate date] timeIntervalSince1970] * 1000)),
                               @"reply_to": reply ?: @"" };
    [self mergeMessages:@[ pending ]];
    [self reloadKeepingBottom:YES];

    [[OBClient shared] sendText:text toRoom:self.roomID replyTo:reply completion:^(id json, NSError *error) {
        NSUInteger idx = [self indexOfEvent:tempID];
        if (idx == NSNotFound) return;
        if (error) {
            NSMutableDictionary *failed = [self.messages[idx] mutableCopy];
            failed[@"body"] = [text stringByAppendingString:@"  ⚠️ not sent"];
            [self.messages replaceObjectAtIndex:idx withObject:failed];
        } else if ([self indexOfEvent:json[@"event_id"]] != NSNotFound) {
            [self.messages removeObjectAtIndex:idx];
        } else {
            NSMutableDictionary *sent = [self.messages[idx] mutableCopy];
            sent[@"id"] = json[@"event_id"];
            [self.messages replaceObjectAtIndex:idx withObject:sent];
        }
        [self reloadKeepingBottom:[self isNearBottom]];
    }];
}

- (void)pickPhoto {
    UIActionSheet *sheet = [[UIActionSheet alloc] initWithTitle:nil delegate:self cancelButtonTitle:@"Cancel"
                                         destructiveButtonTitle:nil otherButtonTitles:@"Take Photo", @"Choose Photo", nil];
    sheet.tag = 7;
    [sheet showInView:self.view];
}

- (void)photoSheetClicked:(NSInteger)index {
    if (index > 1) return;
    UIImagePickerControllerSourceType src = index == 0 ? UIImagePickerControllerSourceTypeCamera : UIImagePickerControllerSourceTypePhotoLibrary;
    if (![UIImagePickerController isSourceTypeAvailable:src]) return;
    UIImagePickerController *picker = [[UIImagePickerController alloc] init];
    picker.sourceType = src;
    picker.mediaTypes = @[ (NSString *)kUTTypeImage ];
    picker.delegate = self;
    [self presentViewController:picker animated:YES completion:nil];
}

- (void)imagePickerController:(UIImagePickerController *)picker didFinishPickingMediaWithInfo:(NSDictionary *)info {
    UIImage *image = info[UIImagePickerControllerOriginalImage];
    [picker dismissViewControllerAnimated:YES completion:nil];
    if (!image) return;
    self.title = @"Sending photo…";
    [[OBClient shared] sendImage:image toRoom:self.roomID completion:^(id json, NSError *error) {
        self.title = [self.chat[@"name"] length] ? self.chat[@"name"] : @"Chat";
        if (error) {
            [[[UIAlertView alloc] initWithTitle:@"Photo not sent" message:error.localizedDescription delegate:nil
                              cancelButtonTitle:@"OK" otherButtonTitles:nil] show];
        }
    }];
}

- (void)imagePickerControllerDidCancel:(UIImagePickerController *)picker {
    [picker dismissViewControllerAnimated:YES completion:nil];
}

#pragma mark - Keyboard

- (void)keyboardWillChange:(NSNotification *)note {
    CGRect kb = [self.view convertRect:[note.userInfo[UIKeyboardFrameEndUserInfoKey] CGRectValue] fromView:nil];
    BOOL showing = [note.name isEqualToString:UIKeyboardWillShowNotification];
    CGFloat bottom = showing ? kb.origin.y : self.view.bounds.size.height;
    BOOL atBottom = [self isNearBottom];
    [UIView animateWithDuration:[note.userInfo[UIKeyboardAnimationDurationUserInfoKey] doubleValue]
                          delay:0
                        options:([note.userInfo[UIKeyboardAnimationCurveUserInfoKey] integerValue] << 16)
                     animations:^{
                         self.bar.frame = CGRectMake(0, bottom - kBarH, self.view.bounds.size.width, kBarH);
                         self.tableView.frame = CGRectMake(0, 0, self.view.bounds.size.width, bottom - kBarH);
                     }
                     completion:nil];
    if (atBottom && self.messages.count) {
        [self.tableView scrollToRowAtIndexPath:[NSIndexPath indexPathForRow:self.messages.count - 1 inSection:0]
                              atScrollPosition:UITableViewScrollPositionBottom animated:YES];
    }
}

@end
