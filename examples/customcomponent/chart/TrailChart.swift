import UIKit

enum TrailChartFactory: MobileComponentExtensionFactory {
    static let name = "com.example.trailchart/v1"
    static func capabilities() -> [String: String] { [name: "available"] }

    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        let chart = TrailChart()
        try chart.update(payload: payload, emit: emit)
        return chart
    }
}

private final class TrailChart: MobileComponentExtensionView {
    private struct Series: Decodable {
        struct Point: Decodable {
            let id: String
            let label: String
            let value: Int
        }
        let unit: String
        let points: [Point]
    }

    private let column = UIStackView()
    private var disposed = false
    var view: UIView { column }

    init() {
        column.axis = .vertical
        column.spacing = 8
    }

    func update(payload: String, emit: @escaping (String) -> Void) throws {
        guard !disposed else { return }
        let series = try JSONDecoder().decode(Series.self, from: Data(payload.utf8))
        let peak = max(1, series.points.map(\.value).max() ?? 0)
        for (index, point) in series.points.enumerated() {
            let bar: TrailBar
            if index < column.arrangedSubviews.count,
               let previous = column.arrangedSubviews[index] as? TrailBar, previous.key == point.id {
                bar = previous
            } else {
                if index < column.arrangedSubviews.count { remove(at: index) }
                bar = TrailBar(key: point.id)
                column.insertArrangedSubview(bar, at: index)
            }
            bar.configure(label: point.label, value: "\(point.value) \(series.unit)",
                          fraction: Float(point.value) / Float(peak), emit: emit)
        }
        while column.arrangedSubviews.count > series.points.count { remove(at: series.points.count) }
    }

    private func remove(at index: Int) {
        let row = column.arrangedSubviews[index]
        (row as? TrailBar)?.emit = nil
        row.removeFromSuperview()
    }

    func dispose() {
        disposed = true
        while !column.arrangedSubviews.isEmpty { remove(at: column.arrangedSubviews.count - 1) }
    }
}

private final class TrailBar: UIControl {
    let key: String
    var emit: ((String) -> Void)?
    private let title = UILabel()
    private let fill = UIProgressView(progressViewStyle: .default)

    init(key: String) {
        self.key = key
        super.init(frame: .zero)
        isAccessibilityElement = true
        accessibilityTraits = .button
        accessibilityIdentifier = "chart.point." + key
        backgroundColor = .secondarySystemGroupedBackground
        layer.cornerRadius = 12
        title.font = .preferredFont(forTextStyle: .body)
        title.adjustsFontForContentSizeCategory = true
        title.numberOfLines = 0
        for child in [title, fill] as [UIView] {
            child.isAccessibilityElement = false
            child.isUserInteractionEnabled = false
            child.translatesAutoresizingMaskIntoConstraints = false
            addSubview(child)
        }
        NSLayoutConstraint.activate([
            heightAnchor.constraint(greaterThanOrEqualToConstant: 56),
            title.topAnchor.constraint(equalTo: topAnchor, constant: 12),
            title.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 16),
            title.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -16),
            fill.topAnchor.constraint(equalTo: title.bottomAnchor, constant: 8),
            fill.leadingAnchor.constraint(equalTo: title.leadingAnchor),
            fill.trailingAnchor.constraint(equalTo: title.trailingAnchor),
            fill.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -12)
        ])
        addTarget(self, action: #selector(selectPoint), for: .touchUpInside)
    }

    required init?(coder: NSCoder) { return nil }

    func configure(label: String, value: String, fraction: Float, emit: @escaping (String) -> Void) {
        self.emit = emit
        title.text = label + "   " + value
        fill.progress = fraction
        accessibilityLabel = label
        accessibilityValue = value
    }

    override var isHighlighted: Bool {
        didSet { alpha = isHighlighted ? 0.6 : 1 }
    }

    @objc private func selectPoint() { emit?(key) }

    override func accessibilityActivate() -> Bool {
        guard let emit else { return false }
        emit(key)
        return true
    }
}
