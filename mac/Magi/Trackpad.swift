import Foundation

// NSHapticFeedbackManager plays nothing for an app that isn't active, and opening magi's panel doesn't activate it.
actor Trackpad {
    private typealias List = @convention(c) () -> Unmanaged<CFArray>?
    private typealias Identify = @convention(c) (AnyObject, UnsafeMutablePointer<UInt64>) -> Int32
    private typealias Create = @convention(c) (UInt64) -> Unmanaged<AnyObject>?
    private typealias Open = @convention(c) (AnyObject) -> Int32
    private typealias Actuate = @convention(c) (AnyObject, Int32, UInt32, Float, Float) -> Int32

    private let framework = dlopen("/System/Library/PrivateFrameworks/MultitouchSupport.framework/MultitouchSupport", RTLD_LAZY)
    private static let mediumTap: Int32 = 4

    private static let shared = Trackpad()
    private lazy var actuators = open()

    nonisolated static func tap() {
        Task { await shared.tap() }
    }

    private func tap() {
        guard let actuate = function("MTActuatorActuate", as: Actuate.self) else { return }
        for actuator in actuators {
            _ = actuate(actuator, Trackpad.mediumTap, 0, 0, 0)
        }
    }

    private func open() -> [AnyObject] {
        guard let list = function("MTDeviceCreateList", as: List.self),
              let identify = function("MTDeviceGetDeviceID", as: Identify.self),
              let create = function("MTActuatorCreateFromDeviceID", as: Create.self),
              let start = function("MTActuatorOpen", as: Open.self),
              let devices = list()?.takeRetainedValue() as [AnyObject]? else { return [] }
        return devices.compactMap { device in
            var id: UInt64 = 0
            guard identify(device, &id) == 0, let actuator = create(id)?.takeRetainedValue(), start(actuator) == 0 else { return nil }
            return actuator
        }
    }

    private func function<Function>(_ name: String, as type: Function.Type) -> Function? {
        dlsym(framework, name).map { unsafeBitCast($0, to: type) }
    }
}
