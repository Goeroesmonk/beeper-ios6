#import "OBImageViewController.h"
#import "OBClient.h"

@interface OBImageViewController () <UIScrollViewDelegate>
@property (nonatomic, copy) NSString *eventID;
@property (nonatomic, strong) UIScrollView *scroll;
@property (nonatomic, strong) UIImageView *imageView;
@property (nonatomic, strong) UIActivityIndicatorView *spinner;
@end

@implementation OBImageViewController

- (id)initWithEventID:(NSString *)eventID {
    if ((self = [super init])) {
        _eventID = [eventID copy];
        self.title = @"Photo";
    }
    return self;
}

- (void)viewDidLoad {
    [super viewDidLoad];
    self.view.backgroundColor = [UIColor blackColor];
    self.navigationController.navigationBar.barStyle = UIBarStyleBlackTranslucent;
    self.navigationItem.leftBarButtonItem = [[UIBarButtonItem alloc] initWithBarButtonSystemItem:UIBarButtonSystemItemDone
                                                                                          target:self action:@selector(close)];
    self.navigationItem.rightBarButtonItem = [[UIBarButtonItem alloc] initWithBarButtonSystemItem:UIBarButtonSystemItemAction
                                                                                           target:self action:@selector(save)];
    self.scroll = [[UIScrollView alloc] initWithFrame:self.view.bounds];
    self.scroll.autoresizingMask = UIViewAutoresizingFlexibleWidth | UIViewAutoresizingFlexibleHeight;
    self.scroll.delegate = self;
    self.scroll.maximumZoomScale = 4;
    [self.view addSubview:self.scroll];

    self.imageView = [[UIImageView alloc] initWithFrame:self.scroll.bounds];
    self.imageView.contentMode = UIViewContentModeScaleAspectFit;
    self.imageView.autoresizingMask = UIViewAutoresizingFlexibleWidth | UIViewAutoresizingFlexibleHeight;
    self.imageView.image = [[OBClient shared] cachedImageForEvent:self.eventID thumbnail:YES];
    [self.scroll addSubview:self.imageView];

    self.spinner = [[UIActivityIndicatorView alloc] initWithActivityIndicatorStyle:UIActivityIndicatorViewStyleWhiteLarge];
    self.spinner.center = CGPointMake(self.view.bounds.size.width / 2, self.view.bounds.size.height / 2);
    [self.view addSubview:self.spinner];
    [self.spinner startAnimating];

    [[OBClient shared] imageForEvent:self.eventID thumbnail:NO completion:^(UIImage *image) {
        [self.spinner stopAnimating];
        if (image) self.imageView.image = image;
    }];
}

- (UIView *)viewForZoomingInScrollView:(UIScrollView *)scrollView { return self.imageView; }

- (void)close { [self dismissViewControllerAnimated:YES completion:nil]; }

- (void)save {
    if (self.imageView.image) UIImageWriteToSavedPhotosAlbum(self.imageView.image, nil, NULL, NULL);
    self.navigationItem.rightBarButtonItem.enabled = NO;
    self.title = @"Saved";
}

@end
