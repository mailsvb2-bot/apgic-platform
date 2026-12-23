import UIKit
import AVFoundation
import React
import React_RCTAppDelegate
import ReactAppDependencyProvider

@main
class AppDelegate: UIResponder, UIApplicationDelegate {
  var window: UIWindow?

  var reactNativeDelegate: ReactNativeDelegate?
  var reactNativeFactory: RCTReactNativeFactory?

  private let capabilityStates = Set([
    "UNKNOWN",
    "NOT_REQUESTED",
    "GRANTED",
    "DENIED",
    "RESTRICTED",
    "UNAVAILABLE",
  ])

  func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
  ) -> Bool {
    let delegate = ReactNativeDelegate()
    let factory = RCTReactNativeFactory(delegate: delegate)
    delegate.dependencyProvider = RCTAppDependencyProvider()

    reactNativeDelegate = delegate
    reactNativeFactory = factory

    window = UIWindow(frame: UIScreen.main.bounds)

    var initialProperties: [String: Any] = [
      "deviceCapability": "MICROPHONE",
      "deviceCapabilityState": microphoneState(),
      "compatibilityPlatform": "IOS",
      "appVersion": Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0.0.0",
      "buildNumber": Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "0",
    ]

#if !DEBUG
    initialProperties["remoteConfigBaseURL"] = "https://apgic.ru"
    if let trustedKeyID = Bundle.main.object(
      forInfoDictionaryKey: "APGICRemoteConfigTrustedKeyID"
    ) as? String,
       let trustedPublicKey = Bundle.main.object(
         forInfoDictionaryKey: "APGICRemoteConfigTrustedPublicKeyBase64"
       ) as? String,
       !trustedKeyID.isEmpty,
       !trustedPublicKey.isEmpty,
       !trustedKeyID.contains("$("),
       !trustedPublicKey.contains("$(") {
      initialProperties["remoteConfigTrustedKeyID"] = trustedKeyID
      initialProperties["remoteConfigTrustedPublicKeyBase64"] = trustedPublicKey
    }
#endif

#if DEBUG
    let environment = ProcessInfo.processInfo.environment
    let installationE2EKeys = [
      "APGIC_E2E_INSTALLATION_BASE_URL": "installationE2EBaseURL",
      "APGIC_E2E_SESSION_COOKIE": "installationE2ESessionCookie",
      "APGIC_E2E_INSTALLATION_ID": "installationE2EInstallationID",
      "APGIC_E2E_INSTALLATION_PLATFORM": "installationE2EPlatform",
      "APGIC_E2E_WORKSPACE_BASE_URL": "workspaceE2EBaseURL",
      "APGIC_E2E_WORKSPACE_SESSION_COOKIE": "workspaceE2ESessionCookie",
      "APGIC_E2E_AUTHZ_BASE_URL": "authzE2EBaseURL",
      "APGIC_E2E_AUTHZ_SESSION_COOKIE": "authzE2ESessionCookie",
      "APGIC_E2E_AUTHZ_OWN_ORGANIZATION_ID": "authzE2EOwnOrganizationID",
      "APGIC_E2E_AUTHZ_FOREIGN_ORGANIZATION_ID": "authzE2EForeignOrganizationID",
      "APGIC_E2E_AUTHZ_FOREIGN_PRIVATE_MARKER": "authzE2EForeignPrivateMarker",
      "APGIC_E2E_AUTHZ_SURFACE": "authzE2ESurface",
      "APGIC_E2E_ORG_PRODUCT_BASE_URL": "orgProductE2EBaseURL",
      "APGIC_E2E_ORG_PRODUCT_SESSION_COOKIE": "orgProductE2ESessionCookie",
      "APGIC_E2E_ORG_PRODUCT_SURFACE": "orgProductE2ESurface",
      "APGIC_E2E_DELETION_BASE_URL": "deletionE2EBaseURL",
      "APGIC_E2E_DELETION_SESSION_COOKIE": "deletionE2ESessionCookie",
      "APGIC_E2E_DELETION_IDENTITY_ID": "deletionE2EIdentityID",
      "APGIC_E2E_DELETION_REQUEST_ID": "deletionE2ERequestID",
      "APGIC_E2E_DELETION_PLATFORM": "deletionE2EPlatform",
      "APGIC_E2E_DEMAND_BASE_URL": "demandE2EBaseURL",
      "APGIC_E2E_DEMAND_SESSION_COOKIE": "demandE2ESessionCookie",
      "APGIC_E2E_DEMAND_FREE_TEXT": "demandE2EFreeText",
      "APGIC_E2E_DEMAND_CORRECTED_TOPICS": "demandE2ECorrectedTopics",
      "APGIC_E2E_DEEP_LINK_BASE_URL": "deepLinkAPIBaseURL",
      "APGIC_E2E_DEEP_LINK_SESSION_COOKIE": "deepLinkE2ESessionCookie",
      "APGIC_E2E_DEEP_LINK_URL": "deepLinkE2EURL",
      "APGIC_E2E_NOTIFICATION_BASE_URL": "notificationE2EBaseURL",
      "APGIC_E2E_NOTIFICATION_SESSION_COOKIE": "notificationE2ESessionCookie",
      "APGIC_E2E_NOTIFICATION_DELIVERY_ID": "notificationE2EDeliveryID",
      "APGIC_E2E_NOTIFICATION_INTENT_ID": "notificationE2EIntentID",
      "APGIC_E2E_OFFLINE_MUTATION_BASE_URL": "offlineMutationE2EBaseURL",
      "APGIC_E2E_OFFLINE_MUTATION_SESSION_COOKIE": "offlineMutationE2ESessionCookie",
      "APGIC_E2E_OFFLINE_MUTATION_HOLD_ID": "offlineMutationE2EHoldID",
      "APGIC_E2E_OFFLINE_MUTATION_IDEMPOTENCY_KEY": "offlineMutationE2EIdempotencyKey",
      "APGIC_E2E_OFFLINE_MUTATION_METHOD_CODE": "offlineMutationE2EMethodCode",
      "APGIC_E2E_REALTIME_EVENTS": "realtimeE2EEvents",
      "APGIC_E2E_REALTIME_RECONNECT_FAILURES": "realtimeE2EReconnectFailures",
      "APGIC_E2E_REALTIME_CONSULTATION_ID": "realtimeE2EConsultationID",
      "APGIC_E2E_COMPATIBILITY_BASE_URL": "compatibilityBaseURL",
      "APGIC_E2E_REMOTE_CONFIG_BASE_URL": "remoteConfigBaseURL",
      "APGIC_E2E_REMOTE_CONFIG_KEY_ID": "remoteConfigTrustedKeyID",
      "APGIC_E2E_REMOTE_CONFIG_PUBLIC_KEY_BASE64": "remoteConfigTrustedPublicKeyBase64",
      "APGIC_E2E_APP_VERSION": "appVersion",
      "APGIC_E2E_BUILD_NUMBER": "buildNumber",
      "APGIC_E2E_CONTRACT_VERSION": "compatibilityContractVersion",
    ]
    for (environmentKey, propertyKey) in installationE2EKeys {
      if let value = environment[environmentKey], !value.isEmpty {
        initialProperties[propertyKey] = value
      }
    }
    // simctl launch arguments belong to this particular freshly installed app.
    // Do not let a retained SIMCTL_CHILD default from the previous probe mask
    // the deliberately unsupported contract. This is debug-only test input.
    let contractArgument = "--apgic-e2e-contract="
    if let argument = ProcessInfo.processInfo.arguments.first(where: { $0.hasPrefix(contractArgument) }) {
      let contract = String(argument.dropFirst(contractArgument.count))
      if ["0.8.0-r2-offline-sync", "0.7.0-unsupported"].contains(contract) {
        initialProperties["compatibilityContractVersion"] = contract
      }
    }
    if environment["APGIC_E2E_ACCESSIBILITY"] == "true" {
      initialProperties["accessibilityE2EEnabled"] = true
    }
#endif

    factory.startReactNative(
      withModuleName: "APGIC",
      in: window,
      initialProperties: initialProperties,
      launchOptions: launchOptions
    )

    return true
  }

  func application(
    _ app: UIApplication,
    open url: URL,
    options: [UIApplication.OpenURLOptionsKey: Any] = [:]
  ) -> Bool {
    RCTLinkingManager.application(app, open: url, options: options)
  }

  func application(
    _ application: UIApplication,
    continue userActivity: NSUserActivity,
    restorationHandler: @escaping ([UIUserActivityRestoring]?) -> Void
  ) -> Bool {
    RCTLinkingManager.application(
      application,
      continue: userActivity,
      restorationHandler: restorationHandler
    )
  }

  private func microphoneState() -> String {
#if DEBUG
    if let override = ProcessInfo.processInfo.environment["APGIC_E2E_CAPABILITY_STATE"],
       capabilityStates.contains(override) {
      NSLog("APGIC_E2E_CAPABILITY_OVERRIDE_APPLIED state=%@", override)
      return override
    }
    if ProcessInfo.processInfo.environment["APGIC_E2E_CAPABILITY_STATE"] != nil {
      NSLog("APGIC_E2E_CAPABILITY_OVERRIDE_REJECTED")
    }
#endif

    switch AVAudioSession.sharedInstance().recordPermission {
    case .undetermined:
      return "NOT_REQUESTED"
    case .denied:
      return "DENIED"
    case .granted:
      return "GRANTED"
    @unknown default:
      return "UNKNOWN"
    }
  }
}

class ReactNativeDelegate: RCTDefaultReactNativeFactoryDelegate {
  override func sourceURL(for bridge: RCTBridge) -> URL? {
    self.bundleURL()
  }

  override func bundleURL() -> URL? {
#if DEBUG
    let environment = ProcessInfo.processInfo.environment
    if environment["APGIC_E2E_USE_EMBEDDED_BUNDLE"] == "true" {
      return Bundle.main.url(forResource: "main", withExtension: "jsbundle")
    }
    if let explicitE2EURL = environment["APGIC_E2E_METRO_URL"],
       !explicitE2EURL.isEmpty,
       let url = URL(string: explicitE2EURL) {
      return url
    }
    return RCTBundleURLProvider.sharedSettings().jsBundleURL(forBundleRoot: "index")
#else
    Bundle.main.url(forResource: "main", withExtension: "jsbundle")
#endif
  }
}