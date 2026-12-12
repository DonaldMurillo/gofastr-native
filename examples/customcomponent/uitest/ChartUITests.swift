import XCTest

final class ChartUITests: XCTestCase {
    func testPointAccessibilityUpdateAndReturn() {
        continueAfterFailure = false
        let app = XCUIApplication(bundleIdentifier: "com.example.trailrides")
        app.terminate()
        app.launch()
        let canal = app.buttons["chart.point.canal"]
        let park = app.buttons["chart.point.park"]
        let change = app.buttons["native.action.switch"]
        XCTAssertTrue(park.waitForExistence(timeout: 15))
        for i in 0..<6 {
            let distance = i.isMultiple(of: 2) ? "18 km" : "26 km"
            let updated = XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == %@", distance), object: canal)
            wait(for: [updated], timeout: 5)
            XCTAssertEqual(canal.label, "Canal path")
            XCTAssertGreaterThanOrEqual(canal.frame.height, 44)
            XCTAssertEqual(park.exists, i.isMultiple(of: 2))
            canal.tap()
            let detail = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", distance)).firstMatch
            XCTAssertTrue(detail.waitForExistence(timeout: 5))
            app.navigationBars.buttons["BackButton"].firstMatch.tap()
            XCTAssertTrue(canal.waitForExistence(timeout: 5))
            change.tap()
        }
        XCTAssertTrue(park.waitForExistence(timeout: 5))
    }
}
