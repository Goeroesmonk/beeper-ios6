#import "OBChatListViewController.h"
#import "OBChatViewController.h"
#import "OBPairViewController.h"
#import "OBClient.h"
#import <QuartzCore/QuartzCore.h>

@interface OBChatListViewController () <UISearchBarDelegate>
@property (nonatomic, strong) NSMutableArray *chats;
@property (nonatomic, strong) NSArray *filtered;
@property (nonatomic, strong) UISearchBar *searchBar;
@property (nonatomic, copy) NSString *errorText;
@end

@implementation OBChatListViewController

- (void)viewDidLoad {
    [super viewDidLoad];
    self.title = @"Chats";
    self.chats = [NSMutableArray array];
    self.tableView.rowHeight = 64;
    self.navigationItem.rightBarButtonItem = [[UIBarButtonItem alloc] initWithTitle:@"Connect" style:UIBarButtonItemStyleBordered
                                                                             target:self action:@selector(openPairing)];
    self.refreshControl = [[UIRefreshControl alloc] init];
    [self.refreshControl addTarget:self action:@selector(reload) forControlEvents:UIControlEventValueChanged];

    self.searchBar = [[UISearchBar alloc] initWithFrame:CGRectMake(0, 0, self.view.bounds.size.width, 44)];
    self.searchBar.placeholder = @"Search chats";
    self.searchBar.delegate = self;
    self.tableView.tableHeaderView = self.searchBar;

    NSNotificationCenter *nc = [NSNotificationCenter defaultCenter];
    [nc addObserver:self selector:@selector(onUpdate:) name:OBUpdateNotification object:nil];
    [nc addObserver:self selector:@selector(reload) name:OBPairedNotification object:nil];
    [self reload];
}

- (void)dealloc { [[NSNotificationCenter defaultCenter] removeObserver:self]; }

- (void)viewWillAppear:(BOOL)animated {
    [super viewWillAppear:animated];
    [self.tableView reloadData];
}

- (void)openPairing {
    OBPairViewController *pair = [[OBPairViewController alloc] initWithStyle:UITableViewStyleGrouped];
    [self presentViewController:[[UINavigationController alloc] initWithRootViewController:pair] animated:YES completion:nil];
}

- (void)reload {
    if (![OBClient shared].isPaired) {
        [self.refreshControl endRefreshing];
        return;
    }
    [[OBClient shared] chats:^(id json, NSError *error) {
        [self.refreshControl endRefreshing];
        if (error) {
            self.errorText = error.localizedDescription;
        } else {
            self.errorText = nil;
            self.chats = [json[@"chats"] mutableCopy] ?: [NSMutableArray array];
        }
        [self applyFilter];
    }];
}

- (void)onUpdate:(NSNotification *)note {
    for (NSDictionary *chat in note.userInfo[@"chats"]) {
        NSUInteger idx = [self.chats indexOfObjectPassingTest:^BOOL(NSDictionary *c, NSUInteger i, BOOL *stop) {
            return [c[@"id"] isEqualToString:chat[@"id"]];
        }];
        if ([chat[@"hidden"] boolValue]) {
            // Left, removed, or from an unlinked WhatsApp account.
            if (idx != NSNotFound) [self.chats removeObjectAtIndex:idx];
        } else if (idx != NSNotFound) {
            [self.chats replaceObjectAtIndex:idx withObject:chat];
        } else {
            [self.chats addObject:chat];
        }
    }
    [self.chats sortUsingComparator:^NSComparisonResult(NSDictionary *a, NSDictionary *b) {
        long long x = [a[@"last_ts"] longLongValue], y = [b[@"last_ts"] longLongValue];
        return x > y ? NSOrderedAscending : (x < y ? NSOrderedDescending : NSOrderedSame);
    }];
    [self applyFilter];
}

- (void)applyFilter {
    NSString *q = self.searchBar.text;
    if (q.length) {
        NSPredicate *p = [NSPredicate predicateWithFormat:@"name CONTAINS[cd] %@", q];
        self.filtered = [self.chats filteredArrayUsingPredicate:p];
    } else {
        self.filtered = [self.chats copy];
    }
    NSInteger unread = 0;
    for (NSDictionary *c in self.chats) unread += [c[@"unread"] integerValue] > 0 ? 1 : 0;
    [UIApplication sharedApplication].applicationIconBadgeNumber = unread;
    self.title = unread ? [NSString stringWithFormat:@"Chats (%ld)", (long)unread] : @"Chats";
    [self.tableView reloadData];
}

#pragma mark - Search

- (void)searchBar:(UISearchBar *)searchBar textDidChange:(NSString *)searchText { [self applyFilter]; }
- (void)searchBarSearchButtonClicked:(UISearchBar *)searchBar { [searchBar resignFirstResponder]; }

#pragma mark - Table

- (NSInteger)tableView:(UITableView *)tableView numberOfRowsInSection:(NSInteger)section {
    return self.filtered.count;
}

- (NSString *)tableView:(UITableView *)tableView titleForFooterInSection:(NSInteger)section {
    if (![OBClient shared].isPaired) return @"Not connected. Tap Connect to scan the pairing QR code.";
    if (self.errorText) return self.errorText;
    if (!self.chats.count) return @"No chats yet. The server may still be syncing — pull down to refresh.";
    return nil;
}

- (UITableViewCell *)tableView:(UITableView *)tableView cellForRowAtIndexPath:(NSIndexPath *)indexPath {
    static NSString *ident = @"chat";
    UITableViewCell *cell = [tableView dequeueReusableCellWithIdentifier:ident];
    UILabel *timeLabel, *badge;
    if (!cell) {
        cell = [[UITableViewCell alloc] initWithStyle:UITableViewCellStyleSubtitle reuseIdentifier:ident];
        cell.accessoryType = UITableViewCellAccessoryDisclosureIndicator;
        cell.textLabel.font = [UIFont boldSystemFontOfSize:17];
        cell.detailTextLabel.numberOfLines = 2;
        cell.detailTextLabel.font = [UIFont systemFontOfSize:13];
        cell.detailTextLabel.textColor = [UIColor grayColor];

        timeLabel = [[UILabel alloc] initWithFrame:CGRectMake(cell.contentView.bounds.size.width - 78, 6, 70, 16)];
        timeLabel.tag = 101;
        timeLabel.font = [UIFont systemFontOfSize:12];
        timeLabel.textColor = [UIColor colorWithRed:0.2 green:0.4 blue:0.8 alpha:1];
        timeLabel.textAlignment = NSTextAlignmentRight;
        timeLabel.backgroundColor = [UIColor clearColor];
        timeLabel.autoresizingMask = UIViewAutoresizingFlexibleLeftMargin;
        [cell.contentView addSubview:timeLabel];

        badge = [[UILabel alloc] initWithFrame:CGRectMake(cell.contentView.bounds.size.width - 34, 34, 26, 20)];
        badge.tag = 102;
        badge.font = [UIFont boldSystemFontOfSize:13];
        badge.textColor = [UIColor whiteColor];
        badge.textAlignment = NSTextAlignmentCenter;
        badge.backgroundColor = [UIColor colorWithRed:0.2 green:0.45 blue:0.95 alpha:1];
        badge.layer.cornerRadius = 10;
        badge.layer.masksToBounds = YES;
        badge.autoresizingMask = UIViewAutoresizingFlexibleLeftMargin;
        [cell.contentView addSubview:badge];
    } else {
        timeLabel = (UILabel *)[cell.contentView viewWithTag:101];
        badge = (UILabel *)[cell.contentView viewWithTag:102];
    }
    NSDictionary *chat = self.filtered[indexPath.row];
    NSString *name = [chat[@"name"] length] ? chat[@"name"] : @"Unnamed chat";
    cell.textLabel.text = name;
    cell.detailTextLabel.text = chat[@"last_text"];
    timeLabel.text = OBFormatTime([chat[@"last_ts"] longLongValue], NO);
    NSInteger unread = [chat[@"unread"] integerValue];
    badge.hidden = unread == 0;
    badge.text = unread > 99 ? @"99+" : [NSString stringWithFormat:@"%ld", (long)unread];
    return cell;
}

- (void)tableView:(UITableView *)tableView didSelectRowAtIndexPath:(NSIndexPath *)indexPath {
    [self.searchBar resignFirstResponder];
    NSDictionary *chat = self.filtered[indexPath.row];
    NSMutableDictionary *read = [chat mutableCopy];
    read[@"unread"] = @0;
    NSUInteger idx = [self.chats indexOfObject:chat];
    if (idx != NSNotFound) [self.chats replaceObjectAtIndex:idx withObject:read];
    OBChatViewController *vc = [[OBChatViewController alloc] initWithChat:read];
    [self.navigationController pushViewController:vc animated:YES];
    [self applyFilter];
}

@end
