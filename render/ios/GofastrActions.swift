import Foundation

struct MobileAction: Decodable, Equatable {
    let id: String
    let label: String
    let icon: String?
    let leading: Bool?
    let primary: Bool?
    let commit: Bool?
}

struct MobileToolbarPlan {
    let leading: [MobileAction]
    let primary: MobileAction?
    let overflow: [MobileAction]

    init(_ actions: [MobileAction]) {
        leading = actions.filter { $0.leading == true }
        let trailing = actions.filter { $0.leading != true }
        let selected = trailing.first { $0.primary == true } ?? trailing.first
        primary = selected
        overflow = trailing.filter { $0.id != selected?.id }
    }
}
