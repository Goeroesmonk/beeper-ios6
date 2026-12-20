#import "OBPairViewController.h"
#import "OBClient.h"
#ifdef OB_HAS_ZBAR
#import "ZBarSDK/ZBarSDK.h"
#endif

@interface OBPairViewController () <UITextFieldDelegate
#ifdef OB_HAS_ZBAR
, ZBarReaderDelegate
#endif
>
@property (nonatomic, strong) UITextField *serverField;
@property (nonatomic, strong) UITextField *tokenField;
@property (nonatomic, copy) NSString *statusText;
@property (nonatomic) BOOL busy;
@end

enum { kSectionScan, kSectionManual, kSectionStatus, kSectionCount };

@implementation OBPairViewController

- (void)viewDidLoad {
    [super viewDidLoad];
    self.title = @"Connect";
    if ([OBClient shared].isPaired) {
        self.navigationItem.leftBarButtonItem = [[UIBarButtonItem alloc] initWithBarButtonSystemItem:UIBarButtonSystemItemCancel
                                                                                              target:self action:@selector(close)];
    }
    self.serverField = [self makeField:@"https://myserver:8443"];
    self.serverField.keyboardType = UIKeyboardTypeURL;
    self.serverField.text = [OBClient shared].baseURL;
    self.tokenField = [self makeField:@"Pairing token"];
    self.tokenField.secureTextEntry = YES;
    self.tokenField.returnKeyType = UIReturnKeyGo;
    self.statusText = [OBClient shared].isPaired ? [NSString stringWithFormat:@"Paired with %@", [OBClient shared].baseURL] : nil;
}

- (UITextField *)makeField:(NSString *)placeholder {
    UITextField *f = [[UITextField alloc] initWithFrame:CGRectMake(0, 0, 200, 24)];
    f.placeholder = placeholder;
    f.autocapitalizationType = UITextAutocapitalizationTypeNone;
    f.autocorrectionType = UITextAutocorrectionTypeNo;
    f.clearButtonMode = UITextFieldViewModeWhileEditing;
    f.delegate = self;
    return f;
}

- (void)close { [self dismissViewControllerAnimated:YES completion:nil]; }

#pragma mark - Table

- (NSInteger)numberOfSectionsInTableView:(UITableView *)tableView { return kSectionCount; }

- (NSInteger)tableView:(UITableView *)tableView numberOfRowsInSection:(NSInteger)section {
    switch (section) {
        case kSectionScan: return 1;
        case kSectionManual: return 3;
        case kSectionStatus: return [OBClient shared].isPaired ? 1 : 0;
    }
    return 0;
}

- (NSString *)tableView:(UITableView *)tableView titleForHeaderInSection:(NSInteger)section {
    if (section == kSectionManual) return @"Or enter manually";
    return nil;
}

- (NSString *)tableView:(UITableView *)tableView titleForFooterInSection:(NSInteger)section {
    if (section == kSectionScan) {
#ifdef OB_HAS_ZBAR
        return @"Start the OldBeep server and scan the QR code it shows in its console (or open data/pair.png).";
#else
        return @"This build has no QR scanner. Enter the details below, or tap the oldbeep:// link from the server in Safari.";
#endif
    }
    if (section == kSectionManual) return self.statusText;
    return nil;
}

- (UITableViewCell *)tableView:(UITableView *)tableView cellForRowAtIndexPath:(NSIndexPath *)indexPath {
    UITableViewCell *cell = [[UITableViewCell alloc] initWithStyle:UITableViewCellStyleDefault reuseIdentifier:nil];
    if (indexPath.section == kSectionScan) {
        cell.textLabel.text = @"Scan QR code";
        cell.textLabel.textAlignment = NSTextAlignmentCenter;
#ifndef OB_HAS_ZBAR
        cell.textLabel.textColor = [UIColor grayColor];
        cell.selectionStyle = UITableViewCellSelectionStyleNone;
#endif
    } else if (indexPath.section == kSectionManual) {
        if (indexPath.row < 2) {
            UITextField *f = indexPath.row == 0 ? self.serverField : self.tokenField;
            cell.textLabel.text = indexPath.row == 0 ? @"Server" : @"Token";
            cell.selectionStyle = UITableViewCellSelectionStyleNone;
            f.frame = CGRectMake(100, 11, cell.contentView.bounds.size.width - 115, 24);
            f.autoresizingMask = UIViewAutoresizingFlexibleWidth;
            [cell.contentView addSubview:f];
        } else {
            cell.textLabel.text = self.busy ? @"Connecting…" : @"Connect";
            cell.textLabel.textAlignment = NSTextAlignmentCenter;
        }
    } else {
        cell.textLabel.text = @"Unpair this iPhone";
        cell.textLabel.textColor = [UIColor redColor];
        cell.textLabel.textAlignment = NSTextAlignmentCenter;
    }
    return cell;
}

- (void)tableView:(UITableView *)tableView didSelectRowAtIndexPath:(NSIndexPath *)indexPath {
    [tableView deselectRowAtIndexPath:indexPath animated:YES];
    if (indexPath.section == kSectionScan) {
        [self scan];
    } else if (indexPath.section == kSectionManual && indexPath.row == 2) {
        [self connect];
    } else if (indexPath.section == kSectionStatus) {
        [[OBClient shared] unpair];
        self.statusText = @"Unpaired.";
        self.navigationItem.leftBarButtonItem = nil;
        [self.tableView reloadData];
    }
}

- (BOOL)textFieldShouldReturn:(UITextField *)textField {
    if (textField == self.serverField) [self.tokenField becomeFirstResponder];
    else [self connect];
    return YES;
}

#pragma mark - Pairing

- (void)connect {
    if (self.busy) return;
    [self.view endEditing:YES];
    NSString *server = [self.serverField.text stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceCharacterSet]];
    NSString *token = [self.tokenField.text stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceCharacterSet]];
    if ([server hasPrefix:@"oldbeep://"]) {
        [self pairLink:server];
        return;
    }
    if (!server.length || !token.length) {
        self.statusText = @"Enter both the server address and the token.";
        [self.tableView reloadData];
        return;
    }
    [self begin];
    [[OBClient shared] pairWithServer:server token:token completion:^(id json, NSError *error) { [self finish:json error:error]; }];
}

- (void)pairLink:(NSString *)link {
    [self begin];
    BOOL ok = [[OBClient shared] pairWithLink:link completion:^(id json, NSError *error) { [self finish:json error:error]; }];
    if (!ok) {
        [self finish:nil error:[NSError errorWithDomain:@"OldBeep" code:0
                                               userInfo:@{ NSLocalizedDescriptionKey: @"That QR code isn't an OldBeep pairing code." }]];
    }
}

- (void)begin {
    self.busy = YES;
    self.statusText = @"Connecting…";
    [self.tableView reloadData];
}

- (void)finish:(id)json error:(NSError *)error {
    self.busy = NO;
    if (error) {
        self.statusText = [NSString stringWithFormat:@"Couldn't connect: %@", error.localizedDescription];
        [self.tableView reloadData];
        return;
    }
    self.statusText = [NSString stringWithFormat:@"Connected as %@", json[@"user_id"] ?: @"?"];
    [self.tableView reloadData];
    [self dismissViewControllerAnimated:YES completion:nil];
}

- (void)scan {
#ifdef OB_HAS_ZBAR
    ZBarReaderViewController *reader = [ZBarReaderViewController new];
    reader.readerDelegate = self;
    reader.supportedOrientationsMask = ZBarOrientationMask(UIInterfaceOrientationPortrait);
    [reader.scanner setSymbology:0 config:ZBAR_CFG_ENABLE to:0];
    [reader.scanner setSymbology:ZBAR_QRCODE config:ZBAR_CFG_ENABLE to:1];
    [self presentViewController:reader animated:YES completion:nil];
#else
    [[[UIAlertView alloc] initWithTitle:@"No scanner" message:@"Rebuild with the ZBar SDK in vendor/ZBarSDK to scan QR codes."
                               delegate:nil cancelButtonTitle:@"OK" otherButtonTitles:nil] show];
#endif
}

#ifdef OB_HAS_ZBAR
- (void)imagePickerController:(UIImagePickerController *)picker didFinishPickingMediaWithInfo:(NSDictionary *)info {
    id<NSFastEnumeration> results = [info objectForKey:ZBarReaderControllerResults];
    NSString *data = nil;
    for (ZBarSymbol *symbol in results) { data = symbol.data; break; }
    [picker dismissViewControllerAnimated:YES completion:^{
        if (data) [self pairLink:data];
    }];
}

- (void)imagePickerControllerDidCancel:(UIImagePickerController *)picker {
    [picker dismissViewControllerAnimated:YES completion:nil];
}
#endif

@end
