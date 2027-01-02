import UIKit

enum MobileSemanticSymbols {
    static func systemImage(for icon: String?) -> UIImage? {
        guard let icon, !icon.isEmpty else { return nil }
        let symbols: [String: String] = [
            "compose": "square.and.pencil",
            "info": "info.circle",
            "share": "square.and.arrow.up",
            "file": "doc.text",
            "photo": "photo",
            "audio": "waveform",
            "notes": "note.text",
            "settings": "gearshape",
            "refresh": "arrow.clockwise",
            "device": "iphone",
            "build": "shippingbox",
        ]
        return UIImage(systemName: symbols[icon] ?? "doc.text")
    }
}

final class MobileSortableTableView: UIView, UITableViewDataSource, UITableViewDelegate {
    private var model: MobileTable
    private var state: MobileTableState
    private var orderedRows: [MobileTableRow]
    private var localization = MobileScreenLocalization()
    private var busy = false

    private let headerContainer = UIView()
    private let headerStack = UIStackView()
    private let separator = UIView()
    let tableView = UITableView(frame: .zero, style: .plain)
    private var headerButtons: [UIButton] = []

    var onSort: ((String) -> Void)?
    var onToggleSelection: ((String) -> Void)?
    var onActivateRow: ((String) -> Void)?

    init(table: MobileTable, state: MobileTableState, footerView: UIView? = nil) {
        self.model = table
        self.state = state
        self.orderedRows = table.orderedRows(state.order)
        super.init(frame: .zero)
        backgroundColor = .systemGroupedBackground

        headerContainer.translatesAutoresizingMaskIntoConstraints = false
        headerContainer.backgroundColor = .secondarySystemGroupedBackground
        addSubview(headerContainer)

        headerStack.axis = .horizontal
        headerStack.alignment = .center
        headerStack.distribution = .fillEqually
        headerStack.spacing = 8
        headerStack.translatesAutoresizingMaskIntoConstraints = false
        headerContainer.addSubview(headerStack)

        separator.translatesAutoresizingMaskIntoConstraints = false
        separator.backgroundColor = .separator
        headerContainer.addSubview(separator)

        tableView.translatesAutoresizingMaskIntoConstraints = false
        tableView.backgroundColor = .systemGroupedBackground
        tableView.dataSource = self
        tableView.delegate = self
        tableView.rowHeight = UITableView.automaticDimension
        tableView.estimatedRowHeight = 56
        tableView.keyboardDismissMode = .onDrag
        tableView.register(MobileTableRowCell.self, forCellReuseIdentifier: MobileTableRowCell.reuseIdentifier)
        tableView.tableFooterView = footerView
        addSubview(tableView)

        NSLayoutConstraint.activate([
            headerContainer.topAnchor.constraint(equalTo: safeAreaLayoutGuide.topAnchor),
            headerContainer.leadingAnchor.constraint(equalTo: leadingAnchor),
            headerContainer.trailingAnchor.constraint(equalTo: trailingAnchor),

            headerStack.topAnchor.constraint(equalTo: headerContainer.topAnchor, constant: 6),
            headerStack.bottomAnchor.constraint(equalTo: separator.topAnchor, constant: -6),
            headerStack.leadingAnchor.constraint(equalTo: headerContainer.layoutMarginsGuide.leadingAnchor),
            headerStack.trailingAnchor.constraint(equalTo: headerContainer.layoutMarginsGuide.trailingAnchor),

            separator.leadingAnchor.constraint(equalTo: headerContainer.leadingAnchor),
            separator.trailingAnchor.constraint(equalTo: headerContainer.trailingAnchor),
            separator.bottomAnchor.constraint(equalTo: headerContainer.bottomAnchor),
            separator.heightAnchor.constraint(equalToConstant: 0.5),

            tableView.topAnchor.constraint(equalTo: headerContainer.bottomAnchor),
            tableView.leadingAnchor.constraint(equalTo: leadingAnchor),
            tableView.trailingAnchor.constraint(equalTo: trailingAnchor),
            tableView.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])

        rebuildHeaders()
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func layoutSubviews() {
        super.layoutSubviews()
        sizeFooter()
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        if previousTraitCollection?.preferredContentSizeCategory != traitCollection.preferredContentSizeCategory {
            rebuildHeaders()
            tableView.reloadData()
            sizeFooter()
        }
    }

    func applyLocalization(_ localization: MobileScreenLocalization) {
        guard self.localization != localization else { return }
        self.localization = localization
        if orderedRows.isEmpty { tableView.reloadData() }
    }

    func update(table: MobileTable, state: MobileTableState, busy: Bool) {
        let columnsChanged = model.columns != table.columns || (model.selection != nil) != (table.selection != nil)
        let orderChanged = self.state.order != state.order
        let rows = table.orderedRows(state.order)
        let rowsChanged = columnsChanged || orderedRows != rows || self.state.selectedID != state.selectedID || model.empty != table.empty
        self.model = table
        self.state = state
        self.orderedRows = rows
        if columnsChanged { rebuildHeaders() }
        else if orderChanged { updateSortButtons() }
        setBusy(busy)
        if rowsChanged { tableView.reloadData() }
        sizeFooter()
    }

    func setBusy(_ value: Bool) {
        busy = value
        tableView.isUserInteractionEnabled = !value
        headerContainer.isUserInteractionEnabled = !value
    }

    func setFooterView(_ footer: UIView?) {
        tableView.tableFooterView = footer
        sizeFooter()
    }

    func sizeFooter() {
        guard let footer = tableView.tableFooterView, tableView.bounds.width > 0 else { return }
        let size = footer.systemLayoutSizeFitting(
            CGSize(width: tableView.bounds.width, height: 0),
            withHorizontalFittingPriority: .required,
            verticalFittingPriority: .fittingSizeLevel
        )
        if footer.frame.width != tableView.bounds.width || abs(footer.frame.height - size.height) > 0.5 {
            footer.frame = CGRect(x: 0, y: 0, width: tableView.bounds.width, height: size.height)
            tableView.tableFooterView = footer
        }
    }

    func scrollAnchor() -> (String?, CGFloat, CGPoint) {
        let indexPath = tableView.indexPathsForVisibleRows?.first
        let identifier = indexPath.flatMap { orderedRows.indices.contains($0.row) ? orderedRows[$0.row].id : nil }
        let offset = indexPath.map { tableView.contentOffset.y - tableView.rectForRow(at: $0).minY } ?? 0
        return (identifier, offset, tableView.contentOffset)
    }

    func restoreScroll(_ anchor: (String?, CGFloat, CGPoint)) {
        tableView.layoutIfNeeded()
        var position = anchor.2
        if let identifier = anchor.0, let index = orderedRows.firstIndex(where: { $0.id == identifier }) {
            position.y = tableView.rectForRow(at: IndexPath(row: index, section: 0)).minY + anchor.1
        }
        let minY = -tableView.adjustedContentInset.top
        let maxY = max(minY, tableView.contentSize.height - tableView.bounds.height + tableView.adjustedContentInset.bottom)
        position.y = max(minY, min(position.y, maxY))
        tableView.setContentOffset(position, animated: false)
    }

    private func rebuildHeaders() {
        for subview in headerStack.arrangedSubviews {
            headerStack.removeArrangedSubview(subview)
            subview.removeFromSuperview()
        }
        headerButtons.removeAll()
        headerContainer.directionalLayoutMargins = NSDirectionalEdgeInsets(
            top: 0,
            leading: model.selection != nil ? 56 : 16,
            bottom: 0,
            trailing: 16
        )

        for column in model.columns {
            if column.isSortable {
                let button = UIButton(type: .system)
                button.contentHorizontalAlignment = .leading
                button.titleLabel?.font = Self.headerFont()
                button.titleLabel?.adjustsFontForContentSizeCategory = true
                button.titleLabel?.numberOfLines = 0
                button.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
                button.accessibilityIdentifier = "native.table.header.\(column.id)"
                button.addAction(UIAction { [weak self] _ in
                    guard let self, !self.busy else { return }
                    self.onSort?(column.id)
                }, for: .touchUpInside)
                headerButtons.append(button)
                headerStack.addArrangedSubview(button)
            } else {
                let display = state.headerDisplay(for: column)
                let label = UILabel()
                label.text = display.title
                label.font = Self.headerFont()
                label.adjustsFontForContentSizeCategory = true
                label.textColor = .secondaryLabel
                label.numberOfLines = 0
                label.accessibilityIdentifier = "native.table.header.\(column.id)"
                label.accessibilityLabel = display.accessibilityLabel
                label.accessibilityTraits = [.header]
                label.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
                headerStack.addArrangedSubview(label)
            }
        }
        updateSortButtons()
    }

    private func updateSortButtons() {
        for (button, column) in zip(headerButtons, model.columns.filter(\.isSortable)) {
            let display = state.headerDisplay(for: column)
            let selected = state.order.activeColumn == column.id
            var config = UIButton.Configuration.plain()
            config.title = display.title
            config.contentInsets = NSDirectionalEdgeInsets(top: 6, leading: 4, bottom: 6, trailing: 4)
            config.baseForegroundColor = selected ? MobileAppearance.accent : .label
            button.configuration = config
            button.accessibilityLabel = display.accessibilityLabel
            button.accessibilityValue = display.accessibilityValue
            button.accessibilityHint = display.accessibilityHint
            button.accessibilityTraits = selected ? [.button, .header, .selected] : [.button, .header]
        }
    }

    private static func headerFont() -> UIFont {
        let base = UIFont.preferredFont(forTextStyle: .footnote)
        if let bold = base.fontDescriptor.withSymbolicTraits(.traitBold) {
            return UIFont(descriptor: bold, size: 0)
        }
        return base
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        max(1, orderedRows.count)
    }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        if orderedRows.isEmpty {
            let cell = UITableViewCell(style: .default, reuseIdentifier: nil)
            var content = cell.defaultContentConfiguration()
            content.text = model.empty?.isEmpty == false ? model.empty : localization.text("no_rows", fallback: "No rows.")
            content.textProperties.font = .preferredFont(forTextStyle: .body)
            content.textProperties.color = .secondaryLabel
            content.textProperties.numberOfLines = 0
            content.textProperties.alignment = .center
            cell.contentConfiguration = content
            cell.selectionStyle = .none
            cell.backgroundColor = .secondarySystemGroupedBackground
            cell.accessibilityIdentifier = "native.table.empty"
            return cell
        }
        guard let cell = tableView.dequeueReusableCell(withIdentifier: MobileTableRowCell.reuseIdentifier, for: indexPath) as? MobileTableRowCell,
              orderedRows.indices.contains(indexPath.row) else {
            return UITableViewCell()
        }
        let row = orderedRows[indexPath.row]
        let isSelected = state.selectedID == row.id
        cell.configure(
            row: row,
            columns: model.columns,
            selectable: model.selection != nil,
            selected: isSelected,
            accessibilityRowLabel: state.rowAccessibilityLabel(for: row, columns: model.columns),
            isAccessibilitySize: traitCollection.preferredContentSizeCategory.isAccessibilityCategory,
            onToggleSelect: { [weak self] in
                self?.onToggleSelection?(row.id)
            }
        )
        return cell
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        guard !busy, orderedRows.indices.contains(indexPath.row) else { return }
        let row = orderedRows[indexPath.row]
        guard !row.isDisabled else { return }
        if row.hasDestination {
            onActivateRow?(row.id)
        } else if model.selection != nil {
            onToggleSelection?(row.id)
        }
    }
}

private final class MobileTableRowCell: UITableViewCell {
    static let reuseIdentifier = "MobileTableRowCell"

    private let outerStack = UIStackView()
    private let selectButton = UIButton(type: .system)
    private let columnsStack = UIStackView()
    private var columnLabels: [UILabel] = []
    private var toggleAction: (() -> Void)?

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        backgroundColor = .secondarySystemGroupedBackground

        outerStack.axis = .horizontal
        outerStack.alignment = .center
        outerStack.spacing = 8
        outerStack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(outerStack)

        selectButton.widthAnchor.constraint(equalToConstant: 40).isActive = true
        selectButton.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        selectButton.setContentHuggingPriority(.required, for: .horizontal)
        selectButton.addAction(UIAction { [weak self] _ in
            self?.toggleAction?()
        }, for: .touchUpInside)

        columnsStack.spacing = 8
        columnsStack.translatesAutoresizingMaskIntoConstraints = false

        outerStack.addArrangedSubview(selectButton)
        outerStack.addArrangedSubview(columnsStack)

        NSLayoutConstraint.activate([
            outerStack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 10),
            outerStack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
            outerStack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 12),
            outerStack.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -12),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(
        row: MobileTableRow,
        columns: [MobileTableColumn],
        selectable: Bool,
        selected: Bool,
        accessibilityRowLabel: String,
        isAccessibilitySize: Bool,
        onToggleSelect: @escaping () -> Void
    ) {
        toggleAction = onToggleSelect
        selectButton.isHidden = !selectable
        selectButton.setImage(UIImage(systemName: selected ? "checkmark.circle.fill" : "circle"), for: .normal)
        selectButton.tintColor = selected ? MobileAppearance.accent : .tertiaryLabel
        selectButton.isEnabled = !row.isDisabled
        selectButton.accessibilityIdentifier = "native.table.select.\(row.id)"
        selectButton.accessibilityLabel = "Select \(row.cells.first ?? row.id)"
        selectButton.accessibilityValue = selected ? "Selected" : "Not selected"
        selectButton.accessibilityTraits = selected ? [.button, .selected] : [.button]

        let targetAxis: NSLayoutConstraint.Axis = isAccessibilitySize ? .vertical : .horizontal
        let targetAlignment: UIStackView.Alignment = isAccessibilitySize ? .fill : .center
        let targetDistribution: UIStackView.Distribution = isAccessibilitySize ? .fill : .fillEqually
        if columnsStack.axis != targetAxis { columnsStack.axis = targetAxis }
        if columnsStack.alignment != targetAlignment { columnsStack.alignment = targetAlignment }
        if columnsStack.distribution != targetDistribution { columnsStack.distribution = targetDistribution }

        while columnLabels.count > columns.count {
            let extra = columnLabels.removeLast()
            columnsStack.removeArrangedSubview(extra)
            extra.removeFromSuperview()
        }
        while columnLabels.count < columns.count {
            let label = UILabel()
            label.numberOfLines = 0
            label.adjustsFontForContentSizeCategory = true
            label.isAccessibilityElement = false
            columnLabels.append(label)
            columnsStack.addArrangedSubview(label)
        }

        for (index, column) in columns.enumerated() {
            let value = index < row.cells.count ? row.cells[index] : ""
            let label = columnLabels[index]
            if isAccessibilitySize {
                label.text = "\(column.label): \(value)"
                label.font = .preferredFont(forTextStyle: index == 0 ? .headline : .subheadline)
            } else {
                label.text = value
                label.font = .preferredFont(forTextStyle: index == 0 ? .body : .subheadline)
            }
            label.textColor = index == 0 ? .label : .secondaryLabel
        }

        accessoryType = row.hasDestination ? .disclosureIndicator : .none
        isUserInteractionEnabled = !row.isDisabled
        contentView.alpha = row.isDisabled ? 0.45 : 1
        backgroundColor = selected ? MobileAppearance.accent.withAlphaComponent(0.1) : .secondarySystemGroupedBackground
        selectionStyle = (row.isDisabled || (!row.hasDestination && !selectable)) ? .none : .default

        accessibilityIdentifier = "native.table.row.\(row.id)"
        let separateSelectControl = selectable && row.hasDestination
        if separateSelectControl {
            isAccessibilityElement = false
            selectButton.isAccessibilityElement = true
            columnsStack.isAccessibilityElement = true
            columnsStack.accessibilityLabel = accessibilityRowLabel
            columnsStack.accessibilityValue = selected ? "Selected" : "Not selected"
            var traits: UIAccessibilityTraits = [.button]
            if selected { traits.insert(.selected) }
            if row.isDisabled { traits.insert(.notEnabled) }
            columnsStack.accessibilityTraits = traits
        } else {
            isAccessibilityElement = true
            selectButton.isAccessibilityElement = false
            columnsStack.isAccessibilityElement = false
            accessibilityLabel = accessibilityRowLabel
            accessibilityValue = selectable ? (selected ? "Selected" : "Not selected") : nil
            var traits: UIAccessibilityTraits = []
            if row.hasDestination || selectable { traits.insert(.button) }
            if selected { traits.insert(.selected) }
            if row.isDisabled { traits.insert(.notEnabled) }
            accessibilityTraits = traits
        }
    }
}

final class MobileCollectionGridView: UIView, UICollectionViewDataSource, UICollectionViewDelegate {
    private var rows: [MobileRow] = []
    private var declaredColumns: Int
    private var emptyMessage: String?
    private var headerTitle: String?
    private var footerTitle: String?
    private var selectable = false
    private var selectionMode = false
    private var selectedIDs = Set<String>()
    private var busy = false

    private weak var embeddedHeader: UIView?
    private var embeddedFooter: UIView?

    let collectionView: UICollectionView
    private(set) var refreshControl: UIRefreshControl?

    var onSelectTile: ((String) -> Void)?
    var onToggleSelection: ((String) -> Void)?
    var onRefresh: (() -> Void)?

    init(columns: Int) {
        self.declaredColumns = columns
        weak var layoutRef: MobileCollectionGridView?
        let layout = UICollectionViewCompositionalLayout { _, environment in
            let owner = layoutRef
            let declared = owner?.declaredColumns ?? columns
            let isEmpty = owner?.rows.isEmpty ?? true
            let isAX = environment.traitCollection.preferredContentSizeCategory.isAccessibilityCategory
            let count = isEmpty ? 1 : MobileGridLayoutMetrics.columnCount(
                availableWidth: Double(environment.container.effectiveContentSize.width),
                declaredColumns: declared,
                isAccessibilityCategory: isAX
            )
            let itemSize = NSCollectionLayoutSize(
                widthDimension: .fractionalWidth(1.0 / CGFloat(count)),
                heightDimension: .estimated(isEmpty ? 64 : 116)
            )
            let item = NSCollectionLayoutItem(layoutSize: itemSize)
            let groupSize = NSCollectionLayoutSize(
                widthDimension: .fractionalWidth(1.0),
                heightDimension: .estimated(isEmpty ? 64 : 116)
            )
            let group = NSCollectionLayoutGroup.horizontal(layoutSize: groupSize, subitem: item, count: count)
            group.interItemSpacing = .fixed(CGFloat(MobileGridLayoutMetrics.spacing))
            let section = NSCollectionLayoutSection(group: group)
            section.interGroupSpacing = CGFloat(MobileGridLayoutMetrics.spacing)
            let inset = CGFloat(MobileGridLayoutMetrics.horizontalInset)
            section.contentInsets = NSDirectionalEdgeInsets(top: 12, leading: inset, bottom: 12, trailing: inset)

            var supplementaries: [NSCollectionLayoutBoundarySupplementaryItem] = []
            if owner?.hasHeaderContent == true {
                let headerSize = NSCollectionLayoutSize(widthDimension: .fractionalWidth(1.0), heightDimension: .estimated(44))
                supplementaries.append(NSCollectionLayoutBoundarySupplementaryItem(
                    layoutSize: headerSize,
                    elementKind: UICollectionView.elementKindSectionHeader,
                    alignment: .top
                ))
            }
            if owner?.hasFooterContent == true {
                let footerSize = NSCollectionLayoutSize(widthDimension: .fractionalWidth(1.0), heightDimension: .estimated(44))
                supplementaries.append(NSCollectionLayoutBoundarySupplementaryItem(
                    layoutSize: footerSize,
                    elementKind: UICollectionView.elementKindSectionFooter,
                    alignment: .bottom
                ))
            }
            section.boundarySupplementaryItems = supplementaries
            return section
        }
        collectionView = UICollectionView(frame: .zero, collectionViewLayout: layout)
        super.init(frame: .zero)
        layoutRef = self

        backgroundColor = .systemGroupedBackground
        collectionView.translatesAutoresizingMaskIntoConstraints = false
        collectionView.backgroundColor = .systemGroupedBackground
        collectionView.keyboardDismissMode = .onDrag
        collectionView.alwaysBounceVertical = true
        collectionView.dataSource = self
        collectionView.delegate = self
        collectionView.register(MobileGridTileCell.self, forCellWithReuseIdentifier: MobileGridTileCell.reuseIdentifier)
        collectionView.register(MobileGridEmptyCell.self, forCellWithReuseIdentifier: MobileGridEmptyCell.reuseIdentifier)
        collectionView.register(
            MobileGridSupplementaryContainer.self,
            forSupplementaryViewOfKind: UICollectionView.elementKindSectionHeader,
            withReuseIdentifier: MobileGridSupplementaryContainer.headerIdentifier
        )
        collectionView.register(
            MobileGridSupplementaryContainer.self,
            forSupplementaryViewOfKind: UICollectionView.elementKindSectionFooter,
            withReuseIdentifier: MobileGridSupplementaryContainer.footerIdentifier
        )
        addSubview(collectionView)
        NSLayoutConstraint.activate([
            collectionView.topAnchor.constraint(equalTo: topAnchor),
            collectionView.bottomAnchor.constraint(equalTo: bottomAnchor),
            collectionView.leadingAnchor.constraint(equalTo: leadingAnchor),
            collectionView.trailingAnchor.constraint(equalTo: trailingAnchor),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    private var hasHeaderContent: Bool {
        if let headerTitle, !headerTitle.isEmpty { return true }
        if let stack = embeddedHeader as? UIStackView {
            return stack.arrangedSubviews.contains { !$0.isHidden }
        }
        return embeddedHeader != nil
    }

    private var hasFooterContent: Bool {
        if let footerTitle, !footerTitle.isEmpty { return true }
        if let stack = embeddedFooter as? UIStackView {
            return !stack.arrangedSubviews.isEmpty
        }
        return embeddedFooter != nil
    }

    func setRefreshable(_ enabled: Bool) {
        if enabled {
            if refreshControl == nil {
                let control = UIRefreshControl()
                control.addTarget(self, action: #selector(handleRefresh), for: .valueChanged)
                collectionView.refreshControl = control
                refreshControl = control
            }
        } else {
            collectionView.refreshControl = nil
            refreshControl = nil
        }
    }

    @objc private func handleRefresh() {
        onRefresh?()
    }

    func endRefreshing() {
        refreshControl?.endRefreshing()
    }

    func setBusy(_ value: Bool) {
        busy = value
        collectionView.isUserInteractionEnabled = !value
    }

    func update(
        list: MobileList,
        selected: Set<String>,
        selectionMode: Bool,
        headerView: UIView?,
        footerView: UIView?,
        busy: Bool
    ) {
        self.rows = Array(list.rows.prefix(MobileGridLayoutMetrics.maximumTiles))
        self.declaredColumns = list.grid?.columns ?? 1
        self.emptyMessage = list.empty
        self.headerTitle = list.header
        self.footerTitle = list.footer
        self.selectable = list.selection != nil
        self.selectionMode = selectionMode
        self.selectedIDs = selected
        self.embeddedHeader = headerView
        self.embeddedFooter = footerView
        self.busy = busy
        collectionView.isUserInteractionEnabled = !busy
        collectionView.collectionViewLayout.invalidateLayout()
        collectionView.reloadData()
    }

    func invalidateSupplementaryLayout() {
        collectionView.collectionViewLayout.invalidateLayout()
    }

    func scrollAnchor() -> (String?, CGFloat, CGPoint) {
        let visible = collectionView.indexPathsForVisibleItems.sorted()
        let first = visible.first
        let identifier = first.flatMap { MobileGridState.tile(at: $0.item, in: rows)?.id }
        let offset = first.flatMap { collectionView.layoutAttributesForItem(at: $0) }
            .map { collectionView.contentOffset.y - $0.frame.minY } ?? 0
        return (identifier, offset, collectionView.contentOffset)
    }

    func restoreScroll(_ anchor: (String?, CGFloat, CGPoint)) {
        collectionView.layoutIfNeeded()
        var position = anchor.2
        if let identifier = anchor.0, let index = rows.firstIndex(where: { $0.id == identifier }),
           let attributes = collectionView.layoutAttributesForItem(at: IndexPath(item: index, section: 0)) {
            position.y = attributes.frame.minY + anchor.1
        }
        let minY = -collectionView.adjustedContentInset.top
        let maxY = max(minY, collectionView.contentSize.height - collectionView.bounds.height + collectionView.adjustedContentInset.bottom)
        position.y = max(minY, min(position.y, maxY))
        collectionView.setContentOffset(position, animated: false)
    }

    func collectionView(_ collectionView: UICollectionView, numberOfItemsInSection section: Int) -> Int {
        max(1, rows.count)
    }

    func collectionView(_ collectionView: UICollectionView, cellForItemAt indexPath: IndexPath) -> UICollectionViewCell {
        if rows.isEmpty {
            let cell = collectionView.dequeueReusableCell(withReuseIdentifier: MobileGridEmptyCell.reuseIdentifier, for: indexPath) as! MobileGridEmptyCell
            cell.configure(message: emptyMessage?.isEmpty == false ? emptyMessage! : "No items.")
            return cell
        }
        let cell = collectionView.dequeueReusableCell(withReuseIdentifier: MobileGridTileCell.reuseIdentifier, for: indexPath) as! MobileGridTileCell
        guard let row = MobileGridState.tile(at: indexPath.item, in: rows) else { return cell }
        let isSelected = selectedIDs.contains(row.id)
        cell.configure(
            row: row,
            selectable: selectable,
            selectionMode: selectionMode,
            selected: isSelected,
            onToggleSelect: { [weak self] in
                self?.onToggleSelection?(row.id)
            }
        )
        return cell
    }

    func collectionView(_ collectionView: UICollectionView, viewForSupplementaryElementOfKind kind: String, at indexPath: IndexPath) -> UICollectionReusableView {
        if kind == UICollectionView.elementKindSectionHeader {
            let view = collectionView.dequeueReusableSupplementaryView(
                ofKind: kind,
                withReuseIdentifier: MobileGridSupplementaryContainer.headerIdentifier,
                for: indexPath
            ) as! MobileGridSupplementaryContainer
            view.configure(title: headerTitle, titleStyle: .footnote, embedded: embeddedHeader, isHeader: true)
            return view
        }
        let view = collectionView.dequeueReusableSupplementaryView(
            ofKind: kind,
            withReuseIdentifier: MobileGridSupplementaryContainer.footerIdentifier,
            for: indexPath
        ) as! MobileGridSupplementaryContainer
        view.configure(title: footerTitle, titleStyle: .footnote, embedded: embeddedFooter, isHeader: false)
        return view
    }

    func collectionView(_ collectionView: UICollectionView, didSelectItemAt indexPath: IndexPath) {
        collectionView.deselectItem(at: indexPath, animated: true)
        guard !busy, let row = MobileGridState.tile(at: indexPath.item, in: rows), row.disabled != true else { return }
        if selectionMode || (row.destination.isEmpty && selectable) {
            onToggleSelection?(row.id)
        } else if !row.destination.isEmpty {
            onSelectTile?(row.id)
        }
    }
}

private final class MobileGridSupplementaryContainer: UICollectionReusableView {
    static let headerIdentifier = "MobileGridHeader"
    static let footerIdentifier = "MobileGridFooter"

    private let stack = UIStackView()
    private let titleLabel = UILabel()

    override init(frame: CGRect) {
        super.init(frame: frame)
        stack.axis = .vertical
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: topAnchor),
            stack.bottomAnchor.constraint(equalTo: bottomAnchor),
            stack.leadingAnchor.constraint(equalTo: leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: trailingAnchor),
        ])
        titleLabel.numberOfLines = 0
        titleLabel.adjustsFontForContentSizeCategory = true
        titleLabel.textColor = .secondaryLabel
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(title: String?, titleStyle: UIFont.TextStyle, embedded: UIView?, isHeader: Bool) {
        for subview in stack.arrangedSubviews {
            stack.removeArrangedSubview(subview)
            subview.removeFromSuperview()
        }
        if isHeader, let embedded {
            embedded.removeFromSuperview()
            stack.addArrangedSubview(embedded)
        }
        if let title, !title.isEmpty {
            titleLabel.text = title
            titleLabel.font = .preferredFont(forTextStyle: titleStyle)
            titleLabel.accessibilityTraits = isHeader ? [.header] : []
            let padded = UIStackView(arrangedSubviews: [titleLabel])
            padded.isLayoutMarginsRelativeArrangement = true
            padded.directionalLayoutMargins = NSDirectionalEdgeInsets(top: 6, leading: 20, bottom: 2, trailing: 20)
            stack.addArrangedSubview(padded)
        }
        if !isHeader, let embedded {
            embedded.removeFromSuperview()
            stack.addArrangedSubview(embedded)
        }
    }
}

private final class MobileGridEmptyCell: UICollectionViewCell {
    static let reuseIdentifier = "MobileGridEmptyCell"
    private let label = UILabel()

    override init(frame: CGRect) {
        super.init(frame: frame)
        label.translatesAutoresizingMaskIntoConstraints = false
        label.numberOfLines = 0
        label.textAlignment = .center
        label.font = .preferredFont(forTextStyle: .body)
        label.adjustsFontForContentSizeCategory = true
        label.textColor = .secondaryLabel
        contentView.addSubview(label)
        NSLayoutConstraint.activate([
            label.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 24),
            label.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -24),
            label.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 16),
            label.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -16),
        ])
        isUserInteractionEnabled = false
        accessibilityIdentifier = "native.list-empty"
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(message: String) {
        label.text = message
        accessibilityLabel = message
    }
}

private final class MobileGridTileCell: UICollectionViewCell {
    static let reuseIdentifier = "MobileGridTileCell"

    private let stack = UIStackView()
    private let topRow = UIStackView()
    private let iconView = UIImageView()
    private let badgeLabel = UILabel()
    private let selectButton = UIButton(type: .system)
    private let titleLabel = UILabel()
    private let subtitleLabel = UILabel()
    private var toggleAction: (() -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame)
        contentView.backgroundColor = .secondarySystemGroupedBackground
        contentView.layer.cornerRadius = 14
        contentView.layer.masksToBounds = true

        stack.axis = .vertical
        stack.spacing = 6
        stack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(stack)

        topRow.axis = .horizontal
        topRow.alignment = .center
        topRow.spacing = 6

        iconView.contentMode = .scaleAspectFit
        iconView.tintColor = MobileAppearance.accent
        iconView.setContentHuggingPriority(.required, for: .horizontal)
        iconView.widthAnchor.constraint(lessThanOrEqualToConstant: 24).isActive = true
        iconView.heightAnchor.constraint(lessThanOrEqualToConstant: 24).isActive = true

        badgeLabel.font = .preferredFont(forTextStyle: .caption1)
        badgeLabel.adjustsFontForContentSizeCategory = true
        badgeLabel.textColor = MobileAppearance.accent
        badgeLabel.numberOfLines = 1
        badgeLabel.lineBreakMode = .byTruncatingTail

        selectButton.setContentHuggingPriority(.required, for: .horizontal)
        selectButton.widthAnchor.constraint(equalToConstant: 36).isActive = true
        selectButton.heightAnchor.constraint(equalToConstant: 36).isActive = true
        selectButton.addAction(UIAction { [weak self] _ in
            self?.toggleAction?()
        }, for: .touchUpInside)

        topRow.addArrangedSubview(iconView)
        topRow.addArrangedSubview(badgeLabel)
        topRow.addArrangedSubview(UIView())
        topRow.addArrangedSubview(selectButton)

        titleLabel.font = .preferredFont(forTextStyle: .headline)
        titleLabel.adjustsFontForContentSizeCategory = true
        titleLabel.textColor = .label
        titleLabel.numberOfLines = 0

        subtitleLabel.font = .preferredFont(forTextStyle: .subheadline)
        subtitleLabel.adjustsFontForContentSizeCategory = true
        subtitleLabel.textColor = .secondaryLabel
        subtitleLabel.numberOfLines = 0

        stack.addArrangedSubview(topRow)
        stack.addArrangedSubview(titleLabel)
        stack.addArrangedSubview(subtitleLabel)

        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 12),
            stack.bottomAnchor.constraint(lessThanOrEqualTo: contentView.bottomAnchor, constant: -12),
            stack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 12),
            stack.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -12),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(
        row: MobileRow,
        selectable: Bool,
        selectionMode: Bool,
        selected: Bool,
        onToggleSelect: @escaping () -> Void
    ) {
        toggleAction = onToggleSelect
        let disabled = row.disabled == true

        if let image = MobileSemanticSymbols.systemImage(for: row.icon) {
            iconView.image = image
            iconView.isHidden = false
        } else {
            iconView.image = nil
            iconView.isHidden = true
        }

        if let metadata = row.metadata, !metadata.isEmpty {
            badgeLabel.text = metadata
            badgeLabel.isHidden = false
        } else {
            badgeLabel.text = nil
            badgeLabel.isHidden = true
        }

        let showSelectIndicator = selectable && (selectionMode || selected || row.destination.isEmpty)
        selectButton.isHidden = !showSelectIndicator
        selectButton.setImage(UIImage(systemName: selected ? "checkmark.circle.fill" : "circle"), for: .normal)
        selectButton.tintColor = selected ? MobileAppearance.accent : .tertiaryLabel
        selectButton.isEnabled = !disabled
        selectButton.accessibilityIdentifier = "native.select.\(row.id)"
        selectButton.accessibilityLabel = "Select \(row.title)"
        selectButton.accessibilityValue = selected ? "Selected" : "Not selected"
        selectButton.accessibilityTraits = selected ? [.button, .selected] : [.button]

        topRow.isHidden = iconView.isHidden && badgeLabel.isHidden && selectButton.isHidden

        titleLabel.text = row.title
        if let subtitle = row.subtitle, !subtitle.isEmpty {
            subtitleLabel.text = subtitle
            subtitleLabel.isHidden = false
        } else {
            subtitleLabel.text = nil
            subtitleLabel.isHidden = true
        }

        isUserInteractionEnabled = !disabled
        contentView.alpha = disabled ? 0.45 : 1
        contentView.layer.borderWidth = selected ? 2 : 0.5
        contentView.layer.borderColor = (selected ? MobileAppearance.accent : UIColor.separator).cgColor

        let label = MobileGridState.tileAccessibilityLabel(row)
        let value = MobileGridState.tileAccessibilityValue(selected: selected, selectable: selectable, disabled: disabled)
        accessibilityIdentifier = "native.grid.tile.\(row.id)"

        let separateSelectControl = showSelectIndicator && !selectionMode && !row.destination.isEmpty
        if separateSelectControl {
            isAccessibilityElement = false
            selectButton.isAccessibilityElement = true
            titleLabel.isAccessibilityElement = true
            titleLabel.accessibilityLabel = label
            titleLabel.accessibilityValue = value
            var traits: UIAccessibilityTraits = [.button]
            if selected { traits.insert(.selected) }
            if disabled { traits.insert(.notEnabled) }
            titleLabel.accessibilityTraits = traits
            subtitleLabel.isAccessibilityElement = false
            badgeLabel.isAccessibilityElement = false
        } else {
            isAccessibilityElement = true
            selectButton.isAccessibilityElement = false
            titleLabel.isAccessibilityElement = false
            subtitleLabel.isAccessibilityElement = false
            badgeLabel.isAccessibilityElement = false
            accessibilityLabel = label
            accessibilityValue = value
            var traits: UIAccessibilityTraits = [.button]
            if selected { traits.insert(.selected) }
            if disabled { traits.insert(.notEnabled) }
            accessibilityTraits = traits
        }
    }
}

final class MobileRichTextView: UIView, UITextViewDelegate {
    private var document: MobileRichTextDocument
    let textView = UITextView()
    var openExternalURL: ((URL) -> Bool)?

    init(spans: [MobileTextSpan]) {
        self.document = MobileRichTextDocument(spans)
        super.init(frame: .zero)

        textView.translatesAutoresizingMaskIntoConstraints = false
        textView.isEditable = false
        textView.isSelectable = true
        textView.isScrollEnabled = false
        textView.backgroundColor = .clear
        textView.textContainerInset = .zero
        textView.textContainer.lineFragmentPadding = 0
        textView.dataDetectorTypes = []
        textView.adjustsFontForContentSizeCategory = true
        textView.delegate = self
        textView.accessibilityIdentifier = "native.rich-text"
        addSubview(textView)

        NSLayoutConstraint.activate([
            textView.topAnchor.constraint(equalTo: topAnchor),
            textView.bottomAnchor.constraint(equalTo: bottomAnchor),
            textView.leadingAnchor.constraint(equalTo: leadingAnchor),
            textView.trailingAnchor.constraint(equalTo: trailingAnchor),
        ])

        renderAttributedText()
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func update(spans: [MobileTextSpan]) {
        let updated = MobileRichTextDocument(spans)
        guard updated != document else { return }
        let previousSelection = textView.selectedRange
        let sameText = updated.plainText == document.plainText
        document = updated
        renderAttributedText()
        if sameText {
            let maxLength = (textView.attributedText?.length ?? 0)
            let location = min(previousSelection.location, maxLength)
            let length = min(previousSelection.length, max(0, maxLength - location))
            textView.selectedRange = NSRange(location: location, length: length)
        }
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        if previousTraitCollection?.preferredContentSizeCategory != traitCollection.preferredContentSizeCategory {
            renderAttributedText()
        }
    }

    private func renderAttributedText() {
        let bodyFont = UIFont.preferredFont(forTextStyle: .body)
        let boldFont: UIFont
        if let descriptor = bodyFont.fontDescriptor.withSymbolicTraits(.traitBold) {
            boldFont = UIFont(descriptor: descriptor, size: 0)
        } else {
            boldFont = UIFontMetrics(forTextStyle: .body).scaledFont(for: .boldSystemFont(ofSize: bodyFont.pointSize))
        }
        let attributed = NSMutableAttributedString(
            string: document.plainText,
            attributes: [
                .font: bodyFont,
                .foregroundColor: UIColor.label,
            ]
        )
        for run in document.runs where run.bold {
            attributed.addAttribute(.font, value: boldFont, range: run.nsRange)
        }
        textView.attributedText = attributed
    }

    @discardableResult
    private func handleLinkURL(_ url: URL) -> Bool {
        MobileRichTextLinkGuard.open(url) { safeURL in
            if let openExternalURL {
                return openExternalURL(safeURL)
            }
            UIApplication.shared.open(safeURL, options: [:], completionHandler: nil)
            return true
        }
    }

    func textView(_ textView: UITextView, shouldInteractWith URL: URL, in characterRange: NSRange, interaction: UITextItemInteraction) -> Bool {
        _ = handleLinkURL(URL)
        return false
    }

    @available(iOS 17.0, *)
    func textView(_ textView: UITextView, primaryActionFor textItem: UITextItem, defaultAction: UIAction) -> UIAction? {
        guard case .link(let url) = textItem.content else {
            return defaultAction
        }
        return UIAction { [weak self] _ in
            _ = self?.handleLinkURL(url)
        }
    }
}
