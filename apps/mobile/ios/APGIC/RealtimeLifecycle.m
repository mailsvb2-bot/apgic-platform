#import <AVFoundation/AVFoundation.h>
#import <Network/Network.h>
#import <React/RCTBridgeModule.h>
#import <React/RCTEventEmitter.h>
#import <UIKit/UIKit.h>
#import <UserNotifications/UserNotifications.h>

@interface APGICRealtimeLifecycle : RCTEventEmitter <RCTBridgeModule>
@property(nonatomic, assign) BOOL started;
@property(nonatomic, assign) BOOL interrupted;
@property(nonatomic, strong) dispatch_queue_t networkQueue;
@property(nonatomic, strong) nw_path_monitor_t networkMonitor;
@end

@implementation APGICRealtimeLifecycle

RCT_EXPORT_MODULE(APGICRealtimeLifecycle)

- (NSArray<NSString *> *)supportedEvents {
  return @[@"APGICRealtimeLifecycleEvent"];
}

+ (BOOL)requiresMainQueueSetup { return YES; }

RCT_REMAP_METHOD(diagnosticSnapshot,
                 diagnosticSnapshotWithResolver:(RCTPromiseResolveBlock)resolve
                 rejecter:(RCTPromiseRejectBlock)reject) {
  dispatch_async(dispatch_get_main_queue(), ^{
    NSString *microphone = AVAudioSession.sharedInstance.recordPermission == AVAudioSessionRecordPermissionGranted ? @"PASS" : @"WARN";
    nw_path_monitor_t monitor = nw_path_monitor_create();
    dispatch_queue_t queue = dispatch_queue_create("com.apgic.diagnostics.snapshot", DISPATCH_QUEUE_SERIAL);
    __block BOOL finished = NO;
    void (^finish)(NSString *, NSString *) = ^(NSString *network, NSString *transport) {
      if (finished) return;
      finished = YES;
      nw_path_monitor_cancel(monitor);
      [UNUserNotificationCenter.currentNotificationCenter getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *settings) {
        NSString *permission = @"UNKNOWN";
        if (settings.authorizationStatus == UNAuthorizationStatusAuthorized) permission = @"GRANTED";
        else if (settings.authorizationStatus == UNAuthorizationStatusDenied) permission = @"DENIED";
        else if (settings.authorizationStatus == UNAuthorizationStatusProvisional || settings.authorizationStatus == UNAuthorizationStatusEphemeral) permission = @"RESTRICTED";
        resolve(@{@"networkState": network, @"transport": transport, @"microphone": microphone, @"pushPermission": permission});
      }];
    };
    nw_path_monitor_set_update_handler(monitor, ^(nw_path_t path) {
      NSString *transport = @"UNKNOWN";
      if (nw_path_uses_interface_type(path, nw_interface_type_wifi)) transport = @"WIFI";
      else if (nw_path_uses_interface_type(path, nw_interface_type_cellular)) transport = @"CELLULAR";
      else if (nw_path_uses_interface_type(path, nw_interface_type_wired)) transport = @"ETHERNET";
      NSString *network = nw_path_get_status(path) != nw_path_status_satisfied ? @"FAIL" : (nw_path_is_expensive(path) || nw_path_is_constrained(path) ? @"WARN" : @"PASS");
      finish(network, transport);
    });
    nw_path_monitor_set_queue(monitor, queue);
    nw_path_monitor_start(monitor);
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC), queue, ^{ finish(@"UNKNOWN", @"UNKNOWN"); });
  });
}

RCT_REMAP_METHOD(start,
                 startWithResolver:(RCTPromiseResolveBlock)resolve
                 rejecter:(RCTPromiseRejectBlock)reject) {
  dispatch_async(dispatch_get_main_queue(), ^{
    if (self.started) { resolve(nil); return; }
    self.started = YES;
    NSNotificationCenter *center = NSNotificationCenter.defaultCenter;
    [center addObserver:self selector:@selector(appBackground:) name:UIApplicationDidEnterBackgroundNotification object:nil];
    [center addObserver:self selector:@selector(appForeground:) name:UIApplicationWillEnterForegroundNotification object:nil];
    [center addObserver:self selector:@selector(audioRouteChanged:) name:AVAudioSessionRouteChangeNotification object:nil];
    [center addObserver:self selector:@selector(audioInterrupted:) name:AVAudioSessionInterruptionNotification object:nil];
    [center addObserver:self selector:@selector(screenLocked:) name:UIApplicationProtectedDataWillBecomeUnavailable object:nil];
    [center addObserver:self selector:@selector(screenUnlocked:) name:UIApplicationProtectedDataDidBecomeAvailable object:nil];
    [self startNetworkMonitor];
    [self emitMicrophonePermission];
    [self emit:(UIApplication.sharedApplication.protectedDataAvailable ? @"SCREEN_UNLOCKED" : @"SCREEN_LOCKED") route:nil];
    [self emitAudioRoute];
    resolve(nil);
  });
}

RCT_REMAP_METHOD(stop,
                 stopWithResolver:(RCTPromiseResolveBlock)resolve
                 rejecter:(RCTPromiseRejectBlock)reject) {
  dispatch_async(dispatch_get_main_queue(), ^{
    [self stopNative];
    resolve(nil);
  });
}

RCT_REMAP_METHOD(debugEmit,
                 debugEmit:(NSString *)type
                 route:(NSString * _Nullable)route
                 resolver:(RCTPromiseResolveBlock)resolve
                 rejecter:(RCTPromiseRejectBlock)reject) {
#if DEBUG
  // Acknowledge native debug injection only after it has been delivered to
  // RCTEventEmitter on the main queue. Resolving before dispatch_async raced
  // with the JS reducer on loaded iOS simulators and could falsely time out
  // before the event had even entered the React Native bridge.
  dispatch_async(dispatch_get_main_queue(), ^{
    if (!self.started) {
      reject(@"REALTIME_NATIVE_NOT_STARTED",
             @"Realtime lifecycle must be active before event injection", nil);
      return;
    }
    if ([type isEqualToString:@"NETWORK_TRANSPORT_CHANGED"]) {
      NSString *transport = route ?: @"UNKNOWN";
      [self sendEventWithName:@"APGICRealtimeLifecycleEvent"
                        body:@{@"type": type, @"transport": transport}];
    } else {
      NSMutableDictionary *payload = [@{@"type": type} mutableCopy];
      if (route != nil) payload[@"route"] = route;
      [self sendEventWithName:@"APGICRealtimeLifecycleEvent" body:payload];
    }
    resolve(nil);
  });
#else
  reject(@"REALTIME_DEBUG_DISABLED", @"Debug lifecycle injection is disabled", nil);
#endif
}

- (void)invalidate {
  [self stopNative];
  [super invalidate];
}

- (void)stopNative {
  if (!self.started) return;
  self.started = NO;
  [NSNotificationCenter.defaultCenter removeObserver:self];
  if (self.networkMonitor != nil) {
    nw_path_monitor_cancel(self.networkMonitor);
    self.networkMonitor = nil;
  }
}

- (void)startNetworkMonitor {
  self.networkMonitor = nw_path_monitor_create();
  self.networkQueue = dispatch_queue_create("com.apgic.realtime.network", DISPATCH_QUEUE_SERIAL);
  __weak typeof(self) weakSelf = self;
  nw_path_monitor_set_update_handler(self.networkMonitor, ^(nw_path_t path) {
    __strong typeof(weakSelf) self = weakSelf;
    if (!self || !self.started) return;
    NSString *transport = @"OTHER";
    if (nw_path_uses_interface_type(path, nw_interface_type_wifi)) transport = @"WIFI";
    else if (nw_path_uses_interface_type(path, nw_interface_type_cellular)) transport = @"CELLULAR";
    else if (nw_path_uses_interface_type(path, nw_interface_type_wired)) transport = @"ETHERNET";
    [self emitNetworkTransport:transport];

    nw_path_status_t status = nw_path_get_status(path);
    if (status != nw_path_status_satisfied) {
      [self emit:@"NETWORK_OFFLINE" route:nil];
    } else if (nw_path_is_expensive(path) || nw_path_is_constrained(path)) {
      [self emit:@"NETWORK_DEGRADED" route:nil];
    } else {
      [self emit:@"NETWORK_ONLINE" route:nil];
    }
  });
  nw_path_monitor_set_queue(self.networkMonitor, self.networkQueue);
  nw_path_monitor_start(self.networkMonitor);
}

- (void)appBackground:(NSNotification *)notification { [self emit:@"APP_BACKGROUND" route:nil]; }
- (void)appForeground:(NSNotification *)notification {
  [self emit:@"APP_FOREGROUND" route:nil];
  [self emitMicrophonePermission];
}
- (void)audioRouteChanged:(NSNotification *)notification { [self emitAudioRoute]; }
- (void)screenLocked:(NSNotification *)notification { [self emit:@"SCREEN_LOCKED" route:nil]; }
- (void)screenUnlocked:(NSNotification *)notification { [self emit:@"SCREEN_UNLOCKED" route:nil]; }

- (void)audioInterrupted:(NSNotification *)notification {
  NSNumber *value = notification.userInfo[AVAudioSessionInterruptionTypeKey];
  if (value.integerValue == AVAudioSessionInterruptionTypeBegan) {
    self.interrupted = YES;
    [self emit:@"INTERRUPTION_BEGAN" route:nil];
  } else if (self.interrupted) {
    self.interrupted = NO;
    [self emit:@"INTERRUPTION_ENDED" route:nil];
  }
}

- (void)emitMicrophonePermission {
  switch (AVAudioSession.sharedInstance.recordPermission) {
    case AVAudioSessionRecordPermissionGranted:
      [self emit:@"MICROPHONE_PERMISSION_GRANTED" route:nil];
      break;
    case AVAudioSessionRecordPermissionDenied:
    case AVAudioSessionRecordPermissionUndetermined:
    default:
      [self emit:@"MICROPHONE_PERMISSION_REVOKED" route:nil];
      break;
  }
}

- (void)emitNetworkTransport:(NSString *)transport {
  if (!self.started) return;
  dispatch_async(dispatch_get_main_queue(), ^{
    if (self.started) {
      [self sendEventWithName:@"APGICRealtimeLifecycleEvent"
                         body:@{@"type": @"NETWORK_TRANSPORT_CHANGED", @"transport": transport}];
    }
  });
}

- (void)emitAudioRoute {
  NSString *route = @"UNKNOWN";
  for (AVAudioSessionPortDescription *output in AVAudioSession.sharedInstance.currentRoute.outputs) {
    NSString *port = output.portType;
    if ([port isEqualToString:AVAudioSessionPortBluetoothA2DP] || [port isEqualToString:AVAudioSessionPortBluetoothHFP] || [port isEqualToString:AVAudioSessionPortBluetoothLE]) route = @"BLUETOOTH";
    else if ([port isEqualToString:AVAudioSessionPortHeadphones] || [port isEqualToString:AVAudioSessionPortUSBAudio]) route = @"WIRED";
    else if ([port isEqualToString:AVAudioSessionPortBuiltInReceiver]) route = @"EARPIECE";
    else if ([port isEqualToString:AVAudioSessionPortBuiltInSpeaker]) route = @"SPEAKER";
    if (![route isEqualToString:@"UNKNOWN"]) break;
  }
  [self emit:@"AUDIO_ROUTE_CHANGED" route:route];
}

- (void)emit:(NSString *)type route:(NSString * _Nullable)route {
  if (!self.started) return;
  NSMutableDictionary *payload = [@{@"type": type} mutableCopy];
  if (route != nil) payload[@"route"] = route;
  dispatch_async(dispatch_get_main_queue(), ^{
    if (self.started) [self sendEventWithName:@"APGICRealtimeLifecycleEvent" body:payload];
  });
}

@end