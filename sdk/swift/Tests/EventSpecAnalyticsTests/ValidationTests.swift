import Foundation
import Testing

@testable import EventSpecAnalytics

struct ValidationTests {
  private func run(
    _ schema: EventSchema?,
    _ properties: [String: Any?] = [:],
    onDeprecated: ValidationHook.DeprecationHandler? = nil
  ) async throws {
    let hook = ValidationHook(lookup: { _ in schema }, onDeprecated: onDeprecated)
    let hc = HookContext(
      operation: .track,
      eventName: "E",
      context: AnalyticsContext(),
      message: EventEnvelope(eventName: "E", properties: properties))
    _ = try await hook.before(hc, hints: [:])
  }

  private func violations(_ props: [String: PropertySchema], _ values: [String: Any?])
    -> [ValidationViolation]
  {
    ValidationHook.validate(values, against: EventSchema(eventName: "E", properties: props))
  }

  // MARK: - Lifecycle status

  @Test func deletedEventIsBlocked() async {
    await #expect(throws: DeletedEventError(eventName: "E")) {
      try await run(EventSchema(eventName: "E", status: .deleted))
    }
  }

  @Test func deprecatedEventWarnsAndProceeds() async throws {
    let warned = Box<[String]>([])
    try await run(EventSchema(eventName: "E", status: .deprecated)) { name in
      warned.update { $0.append(name) }
    }
    #expect(warned.current == ["E"])
  }

  @Test func warnModeReportsViolationsAndProceeds() async throws {
    let schema = EventSchema(
      eventName: "E", properties: ["x": PropertySchema(type: .string, required: true)], mode: .warn)
    let warned = Box<[ValidationViolation]>([])
    let hook = ValidationHook(
      lookup: { _ in schema }, onWarn: { _, violations in warned.update { $0 += violations } })
    let hc = HookContext(
      operation: .track, eventName: "E", context: AnalyticsContext(),
      message: EventEnvelope(eventName: "E", properties: ["x": 1]))
    _ = try await hook.before(hc, hints: [:])
    #expect(warned.current == [ValidationViolation(field: "x", message: "must be of type string")])
  }

  @Test func warnModeStillBlocksDeletedEvents() async {
    await #expect(throws: DeletedEventError(eventName: "E")) {
      try await run(EventSchema(eventName: "E", status: .deleted, mode: .warn))
    }
  }

  @Test func deprecatedEventStillValidates() async {
    let schema = EventSchema(
      eventName: "E", status: .deprecated,
      properties: ["id": PropertySchema(type: .string, required: true)])
    await #expect(throws: ValidationError.self) { try await run(schema) }
  }

  @Test func draftAndUnregisteredEventsPassThrough() async throws {
    try await run(EventSchema(eventName: "E", status: .draft))
    try await run(nil, ["anything": 1])
  }

  // MARK: - Schema

  @Test func requiredPropertyMustBePresentAndNonNil() {
    let schema = ["id": PropertySchema(type: .string, required: true)]
    #expect(violations(schema, [:]) == [ValidationViolation(field: "id", message: "is required")])
    #expect(violations(schema, ["id": nil]).count == 1)
    #expect(violations(schema, ["id": "x"]).isEmpty)
  }

  @Test func optionalPropertyMayBeAbsent() {
    #expect(violations(["note": PropertySchema(type: .string)], [:]).isEmpty)
  }

  @Test func typesAreChecked() {
    let cases: [(PropertyType, Any, Bool)] = [
      (.string, "s", true), (.string, 1, false),
      (.number, 1.5, true), (.number, 2, true), (.number, true, false), (.number, "1", false),
      (.integer, 3, true), (.integer, 3.0, true), (.integer, 3.5, false), (.integer, false, false),
      (.boolean, true, true), (.boolean, 1, false),
      (.object, ["a": 1] as [String: Any?], true), (.object, [1], false),
      (.array, [1, 2] as [Any?], true), (.array, "a", false),
    ]
    for (type, value, valid) in cases {
      let result = violations(["p": PropertySchema(type: type)], ["p": value])
      #expect(result.isEmpty == valid, "\(value) as \(type)")
    }
  }

  @Test func nonFiniteNumbersAreRejected() {
    for value in [Double.nan, .infinity, -.infinity] {
      #expect(
        violations(["n": PropertySchema(type: .number, maximum: 10)], ["n": value]).count == 1)
      #expect(violations(["n": PropertySchema(type: .integer)], ["n": value]).count == 1)
    }
    #expect(violations(["n": PropertySchema(type: .number)], ["n": Float.nan]).count == 1)
    #expect(violations(["n": PropertySchema(type: .number)], ["n": Float(2.5)]).isEmpty)
  }

  @Test func booleansAreRepresentationAware() {
    let cases: [(PropertyType, Any, Bool, String)] = [
      (.boolean, true, true, "native true"),
      (.boolean, false, true, "native false"),
      (.number, true, false, "native true as number"),
      (.boolean, NSNumber(value: true), true, "NSNumber true"),
      (.number, NSNumber(value: true), false, "NSNumber true as number"),
      (.number, NSNumber(value: 1), true, "NSNumber 1"),
      (.number, NSNumber(value: 0), true, "NSNumber 0"),
      (.integer, NSNumber(value: 1), true, "NSNumber 1 as integer"),
      (.boolean, NSNumber(value: 1), false, "NSNumber 1 as boolean"),
      (.boolean, NSNumber(value: 0), false, "NSNumber 0 as boolean"),
      (.number, NSNumber(value: 2.5), true, "NSNumber 2.5"),
      (.integer, NSNumber(value: 2.5), false, "NSNumber 2.5 as integer"),
    ]
    for (type, value, valid, label) in cases {
      #expect(
        violations(["p": PropertySchema(type: type)], ["p": value]).isEmpty == valid, "\(label)")
    }
  }

  @Test func enumPatternAndRangeAreChecked() {
    let schema = [
      "category": PropertySchema(type: .string, enumValues: ["a", "b"]),
      "sku": PropertySchema(type: .string, pattern: "^SKU-[0-9]+$"),
      "qty": PropertySchema(type: .integer, minimum: 1, maximum: 10),
    ]
    #expect(violations(schema, ["category": "a", "sku": "SKU-12", "qty": 5]).isEmpty)

    let bad = violations(schema, ["category": "z", "sku": "nope", "qty": 11])
    #expect(bad.map(\.field) == ["category", "qty", "sku"])
  }

  @Test func undeclaredPropertiesAreAllowed() {
    #expect(violations(["id": PropertySchema(type: .string)], ["id": "x", "extra": 1]).isEmpty)
  }

  @Test func errorDescribesEveryViolation() {
    let error = ValidationError(
      eventName: "E",
      violations: [
        ValidationViolation(field: "id", message: "is required"),
        ValidationViolation(field: "", message: "bad"),
      ])
    #expect(error.description == "event \"E\" failed schema validation: id: is required; bad")
  }
}
