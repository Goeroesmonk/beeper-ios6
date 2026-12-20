#import "OBAppDelegate.h"
#import "OBClient.h"
#import "OBChatListViewController.h"
#import "OBPairViewController.h"

@implementation OBAppDelegate

- (BOOL)application:(UIApplication *)application didFinishLaunchingWithOptions:(NSDictionary *)launchOptions {
    self.window = [[UIWindow alloc] initWithFrame:[[UIScreen mainScreen] bounds]];
    OBChatListViewController *list = [[OBChatListViewController alloc] initWithStyle:UITableViewStylePlain];
    UINavigationController *nav = [[UINavigationController alloc] initWithRootViewController:list];
    self.window.rootViewController = nav;
    [self.window makeKeyAndVisible];

    if (![OBClient shared].isPaired) {
        dispatch_async(dispatch_get_main_queue(), ^{ [self showPairing]; });
    } else {
        [[OBClient shared] startPolling];
    }
    return YES;
}

- (void)showPairing {
    OBPairViewController *pair = [[OBPairViewController alloc] initWithStyle:UITableViewStyleGrouped];
    UINavigationController *nav = [[UINavigationController alloc] initWithRootViewController:pair];
    [self.window.rootViewController presentViewController:nav animated:YES completion:nil];
}

// oldbeep://pair?... links (e.g. tapped in Safari or Mail) pair directly.
- (BOOL)application:(UIApplication *)application openURL:(NSURL *)url sourceApplication:(NSString *)sourceApplication annotation:(id)annotation {
    return [[OBClient shared] pairWithLink:url.absoluteString completion:^(id json, NSError *error) {
        if (error) {
            [[[UIAlertView alloc] initWithTitle:@"Pairing failed" message:error.localizedDescription delegate:nil
                              cancelButtonTitle:@"OK" otherButtonTitles:nil] show];
        } else {
            [self.window.rootViewController dismissViewControllerAnimated:YES completion:nil];
        }
    }];
}

- (void)applicationDidEnterBackground:(UIApplication *)application {
    [[OBClient shared] stopPolling];
}

- (void)applicationWillEnterForeground:(UIApplication *)application {
    [[OBClient shared] startPolling];
    [[NSNotificationCenter defaultCenter] postNotificationName:OBPairedNotification object:nil];
}

@end
