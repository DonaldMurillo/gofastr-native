import CryptoKit
import Foundation

enum MobileNFCConstants {
    static let capability = "nfc/v1"
    static let readNDEF = "read-ndef"
    static let writeNDEF = "write-ndef"
    static let operations = [readNDEF, writeNDEF]

    static let defaultTimeoutMillis = 10_000
    static let maxTimeoutMillis = 30_000
    static let defaultMaxRecords = 16
    static let maxRecordsLimit = 16
    static let defaultMaxRecordBytes = 4096
    static let maxRecordBytesLimit = 4096
    static let maxTotalPayloadBytes = 16_384
    static let maxTypeBytes = 256
    static let maxWriteTypeBytes = 255
    static let maxLanguageBytes = 63
    static let maxEncodedMessageBytes = 24_576
    static let maxBase64PayloadChars = ((maxRecordBytesLimit + 2) / 3) * 4

    private static let authoritySeparator = "://"

    static let uriPrefixes: [String] = [
        "",
        "http" + authoritySeparator + "www.",
        "https" + authoritySeparator + "www.",
        "http" + authoritySeparator,
        "https" + authoritySeparator,
        "tel:",
        "mailto:",
        "ftp" + authoritySeparator + "anonymous:anonymous@",
        "ftp" + authoritySeparator + "ftp.",
        "ftps" + authoritySeparator,
        "sftp" + authoritySeparator,
        "smb" + authoritySeparator,
        "nfs" + authoritySeparator,
        "ftp" + authoritySeparator,
        "dav" + authoritySeparator,
        "news:",
        "telnet" + authoritySeparator,
        "imap:",
        "rtsp" + authoritySeparator,
        "urn:",
        "pop:",
        "sip:",
        "sips:",
        "tftp" + authoritySeparator,
        "btspp" + authoritySeparator,
        "btl2cap" + authoritySeparator,
        "btgoep" + authoritySeparator,
        "tcpobex" + authoritySeparator,
        "irdaobex" + authoritySeparator,
        "file" + authoritySeparator,
        "urn:epc:id:",
        "urn:epc:tag:",
        "urn:epc:pat:",
        "urn:epc:raw:",
        "urn:epc:",
        "urn:nfc:"
    ]
}

enum MobileNFCValidationError: Error, LocalizedError, Equatable {
    case invalid(String)
    case unsupported(String)

    var errorDescription: String? {
        switch self {
        case .invalid(let message), .unsupported(let message):
            return message
        }
    }
}

private struct MobileNFCAnyCodingKey: CodingKey {
    var stringValue: String
    var intValue: Int?

    init?(stringValue: String) {
        self.stringValue = stringValue
        self.intValue = nil
    }

    init?(intValue: Int) {
        self.stringValue = String(intValue)
        self.intValue = intValue
    }
}

enum MobileNDEFTypeNameFormat: UInt8, Equatable {
    case empty = 0x00
    case wellKnown = 0x01
    case media = 0x02
    case absoluteURI = 0x03
    case external = 0x04
    case unknown = 0x05
    case unchanged = 0x06
}

struct MobileRawNDEFRecord: Equatable {
    let tnf: MobileNDEFTypeNameFormat
    let type: Data
    let identifier: Data
    let payload: Data

    /// Computes the exact NFC Forum NDEF wire byte length for this record.
    var wireLength: Int {
        let shortRecord = payload.count <= 0xFF
        let hasID = !identifier.isEmpty
        return 1 // flags byte (MB/ME/CF/SR/IL/TNF)
            + 1 // TYPE_LENGTH
            + (shortRecord ? 1 : 4) // PAYLOAD_LENGTH
            + (hasID ? 1 : 0) // ID_LENGTH
            + type.count
            + identifier.count
            + payload.count
    }
}

struct MobileNFCPreparedWrite: Equatable {
    let records: [MobileRawNDEFRecord]
    let recordCount: Int
    let encodedBytes: Int
}

struct MobileNFCRecord: Codable, Equatable {
    let kind: String
    var text: String?
    var language: String?
    var uri: String?
    var mimeType: String?
    var external: String?
    var payload: String?

    init(
        kind: String,
        text: String? = nil,
        language: String? = nil,
        uri: String? = nil,
        mimeType: String? = nil,
        external: String? = nil,
        payload: String? = nil
    ) {
        self.kind = kind
        self.text = text
        self.language = language
        self.uri = uri
        self.mimeType = mimeType
        self.external = external
        self.payload = payload
    }

    private enum CodingKeys: String, CodingKey, CaseIterable {
        case kind, text, language, uri, mimeType, external, payload
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.container(keyedBy: MobileNFCAnyCodingKey.self)
        let allowed = Set(CodingKeys.allCases.map(\.rawValue))
        for key in raw.allKeys where !allowed.contains(key.stringValue) {
            throw MobileServiceFailure.invalid
        }
        let container = try decoder.container(keyedBy: CodingKeys.self)
        kind = try container.decode(String.self, forKey: .kind)
        text = try container.decodeIfPresent(String.self, forKey: .text)
        language = try container.decodeIfPresent(String.self, forKey: .language)
        uri = try container.decodeIfPresent(String.self, forKey: .uri)
        mimeType = try container.decodeIfPresent(String.self, forKey: .mimeType)
        external = try container.decodeIfPresent(String.self, forKey: .external)
        payload = try container.decodeIfPresent(String.self, forKey: .payload)
    }

    var wire: [String: Any] {
        var out: [String: Any] = ["kind": kind]
        if let text { out["text"] = text }
        if let language, !language.isEmpty { out["language"] = language }
        if let uri { out["uri"] = uri }
        if let mimeType { out["mimeType"] = mimeType }
        if let external { out["external"] = external }
        if let payload, !payload.isEmpty { out["payload"] = payload }
        return out
    }
}

struct MobileNFCRequest: Codable, Equatable {
    let operation: String
    var timeoutMillis: Int?
    var maxRecords: Int?
    var maxRecordBytes: Int?
    var records: [MobileNFCRecord]?

    init(
        operation: String,
        timeoutMillis: Int? = nil,
        maxRecords: Int? = nil,
        maxRecordBytes: Int? = nil,
        records: [MobileNFCRecord]? = nil
    ) {
        self.operation = operation
        self.timeoutMillis = timeoutMillis
        self.maxRecords = maxRecords
        self.maxRecordBytes = maxRecordBytes
        self.records = records
    }

    private enum CodingKeys: String, CodingKey, CaseIterable {
        case operation, timeoutMillis, maxRecords, maxRecordBytes, records
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.container(keyedBy: MobileNFCAnyCodingKey.self)
        let allowed = Set(CodingKeys.allCases.map(\.rawValue))
        for key in raw.allKeys where !allowed.contains(key.stringValue) {
            throw MobileServiceFailure.invalid
        }
        let container = try decoder.container(keyedBy: CodingKeys.self)
        operation = try container.decode(String.self, forKey: .operation)
        timeoutMillis = try container.decodeIfPresent(Int.self, forKey: .timeoutMillis)
        maxRecords = try container.decodeIfPresent(Int.self, forKey: .maxRecords)
        maxRecordBytes = try container.decodeIfPresent(Int.self, forKey: .maxRecordBytes)
        records = try container.decodeIfPresent([MobileNFCRecord].self, forKey: .records)
    }

    var isWrite: Bool { operation == MobileNFCConstants.writeNDEF }

    var effectiveTimeoutMillis: Int {
        let raw = timeoutMillis ?? 0
        return raw == 0 ? MobileNFCConstants.defaultTimeoutMillis : raw
    }

    var effectiveMaxRecords: Int {
        let raw = maxRecords ?? 0
        return raw == 0 ? MobileNFCConstants.defaultMaxRecords : raw
    }

    var effectiveMaxRecordBytes: Int {
        let raw = maxRecordBytes ?? 0
        return raw == 0 ? MobileNFCConstants.defaultMaxRecordBytes : raw
    }

    func validate() throws {
        let timeout = timeoutMillis ?? 0
        guard (0...MobileNFCConstants.maxTimeoutMillis).contains(timeout) else {
            throw MobileServiceFailure.invalid
        }
        switch operation {
        case MobileNFCConstants.readNDEF:
            guard (records ?? []).isEmpty,
                  (0...MobileNFCConstants.maxRecordsLimit).contains(maxRecords ?? 0),
                  (0...MobileNFCConstants.maxRecordBytesLimit).contains(maxRecordBytes ?? 0) else {
                throw MobileServiceFailure.invalid
            }
        case MobileNFCConstants.writeNDEF:
            guard (maxRecords ?? 0) == 0,
                  (maxRecordBytes ?? 0) == 0,
                  let records, !records.isEmpty, records.count <= MobileNFCConstants.maxRecordsLimit else {
                throw MobileServiceFailure.invalid
            }
            _ = try MobileNFCCodec.encodeWriteMessage(records)
        default:
            throw MobileServiceFailure.unsupported
        }
    }
}

struct MobileNFCResult: Codable, Equatable {
    var tagId: String?
    var records: [MobileNFCRecord]?
    var recordCount: Int?
    var bytesWritten: Int?
    var formatted: Bool?

    init(
        tagId: String? = nil,
        records: [MobileNFCRecord]? = nil,
        recordCount: Int? = nil,
        bytesWritten: Int? = nil,
        formatted: Bool? = nil
    ) {
        self.tagId = tagId
        self.records = records
        self.recordCount = recordCount
        self.bytesWritten = bytesWritten
        self.formatted = formatted
    }

    var wire: [String: Any] {
        var out: [String: Any] = [:]
        if let tagId, !tagId.isEmpty { out["tagId"] = tagId }
        if let records { out["records"] = records.map(\.wire) }
        if let recordCount { out["recordCount"] = recordCount }
        if let bytesWritten { out["bytesWritten"] = bytesWritten }
        if let formatted, formatted { out["formatted"] = true }
        return out
    }
}

enum MobileNFCOpaqueTagID {
    private static let key = SymmetricKey(size: .bits256)

    /// Derives an opaque process-scoped tag token ("nfc-<32 lowercase hex>")
    /// from raw hardware UID bytes without ever returning the raw UID.
    static func derive(from rawID: Data) -> String? {
        guard !rawID.isEmpty else { return nil }
        let mac = HMAC<SHA256>.authenticationCode(for: rawID, using: key)
        var out = "nfc-"
        out.reserveCapacity(36)
        for byte in mac.prefix(16) {
            out += String(format: "%02x", byte)
        }
        return out
    }
}

enum MobileNFCCodec {
    private static let rtdText = Data("T".utf8)
    private static let rtdURI = Data("U".utf8)

    static func encodeWriteMessage(_ records: [MobileNFCRecord]) throws -> MobileNFCPreparedWrite {
        guard !records.isEmpty, records.count <= MobileNFCConstants.maxRecordsLimit else {
            throw MobileNFCValidationError.invalid("NFC write requires between 1 and 16 records.")
        }
        var rawRecords: [MobileRawNDEFRecord] = []
        rawRecords.reserveCapacity(records.count)
        var totalPayloadBytes = 0
        var totalEncodedBytes = 0
        for record in records {
            let (raw, payloadBytes) = try encodeWriteRecord(record)
            totalPayloadBytes += payloadBytes
            if totalPayloadBytes > MobileNFCConstants.maxTotalPayloadBytes {
                throw MobileNFCValidationError.invalid("Combined NDEF payload exceeds 16 KiB limit.")
            }
            totalEncodedBytes += raw.wireLength
            if totalEncodedBytes > MobileNFCConstants.maxEncodedMessageBytes {
                throw MobileNFCValidationError.invalid("Encoded NDEF message exceeds size limit.")
            }
            rawRecords.append(raw)
        }
        guard totalEncodedBytes >= 1, totalEncodedBytes <= MobileNFCConstants.maxEncodedMessageBytes else {
            throw MobileNFCValidationError.invalid("Encoded NDEF message exceeds size limit.")
        }
        return MobileNFCPreparedWrite(records: rawRecords, recordCount: rawRecords.count, encodedBytes: totalEncodedBytes)
    }

    private static func encodeWriteRecord(_ record: MobileNFCRecord) throws -> (MobileRawNDEFRecord, Int) {
        switch record.kind {
        case "text":
            guard record.uri == nil, record.mimeType == nil, record.external == nil, record.payload == nil else {
                throw MobileNFCValidationError.invalid("NDEF text record carries unexpected fields.")
            }
            let text = record.text ?? ""
            let language = record.language ?? ""
            if !language.isEmpty && (!isValidWriteLanguageCode(language) || language.contains("--")) {
                throw MobileNFCValidationError.invalid("Invalid NDEF text language code.")
            }
            guard !text.unicodeScalars.contains("\0") else {
                throw MobileNFCValidationError.invalid("NDEF text record contains NUL bytes.")
            }
            let textBytes = Data(text.utf8)
            guard textBytes.count <= MobileNFCConstants.maxRecordBytesLimit else {
                throw MobileNFCValidationError.invalid("NDEF text record exceeds byte limit.")
            }
            let langBytes = Data(language.utf8)
            var payload = Data(capacity: 1 + langBytes.count + textBytes.count)
            payload.append(UInt8(langBytes.count & 0x3F))
            payload.append(langBytes)
            payload.append(textBytes)
            return (MobileRawNDEFRecord(tnf: .wellKnown, type: rtdText, identifier: Data(), payload: payload), textBytes.count)

        case "uri":
            guard record.text == nil, record.language == nil, record.mimeType == nil, record.external == nil, record.payload == nil else {
                throw MobileNFCValidationError.invalid("NDEF URI record carries unexpected fields.")
            }
            guard let uri = record.uri, !uri.isEmpty, !hasControlChar(uri), !uri.contains(" ") else {
                throw MobileNFCValidationError.invalid("Invalid NDEF URI record.")
            }
            let uriBytes = Data(uri.utf8)
            guard uriBytes.count <= MobileNFCConstants.maxRecordBytesLimit else {
                throw MobileNFCValidationError.invalid("NDEF URI record exceeds byte limit.")
            }
            var prefixCode: UInt8 = 0
            var prefixLength = 0
            for idx in 1..<MobileNFCConstants.uriPrefixes.count {
                let prefix = MobileNFCConstants.uriPrefixes[idx]
                if uri.hasPrefix(prefix), prefix.count > prefixLength {
                    prefixCode = UInt8(idx)
                    prefixLength = prefix.count
                }
            }
            let suffix = String(uri.dropFirst(prefixLength))
            let suffixBytes = Data(suffix.utf8)
            var payload = Data(capacity: 1 + suffixBytes.count)
            payload.append(prefixCode)
            payload.append(suffixBytes)
            return (MobileRawNDEFRecord(tnf: .wellKnown, type: rtdURI, identifier: Data(), payload: payload), uriBytes.count)

        case "mime":
            guard record.text == nil, record.language == nil, record.uri == nil, record.external == nil else {
                throw MobileNFCValidationError.invalid("NDEF MIME record carries unexpected fields.")
            }
            guard let mimeType = record.mimeType,
                  !mimeType.isEmpty,
                  mimeType.utf8.count <= MobileNFCConstants.maxWriteTypeBytes,
                  isPrintableASCII(mimeType),
                  !hasControlChar(mimeType),
                  isValidMIMEType(mimeType) else {
                throw MobileNFCValidationError.invalid("Invalid NDEF MIME type.")
            }
            let payload = try decodeStrictBase64Payload(record.payload)
            return (MobileRawNDEFRecord(tnf: .media, type: Data(mimeType.utf8), identifier: Data(), payload: payload), payload.count)

        case "external":
            guard record.text == nil, record.language == nil, record.uri == nil, record.mimeType == nil else {
                throw MobileNFCValidationError.invalid("NDEF external record carries unexpected fields.")
            }
            guard let external = record.external,
                  !external.isEmpty,
                  external.utf8.count <= MobileNFCConstants.maxWriteTypeBytes,
                  !hasControlChar(external),
                  let colon = external.firstIndex(of: ":") else {
                throw MobileNFCValidationError.invalid("Invalid NDEF external type.")
            }
            let domain = String(external[..<colon])
            let typePart = String(external[external.index(after: colon)...])
            guard isValidExternalDomain(domain), !domain.contains(".."), isNonSpacePrintableASCII(typePart) else {
                throw MobileNFCValidationError.invalid("External record type must be domain:type.")
            }
            let typeBytes = Data(external.utf8)
            guard !typeBytes.isEmpty, typeBytes.count <= MobileNFCConstants.maxWriteTypeBytes else {
                throw MobileNFCValidationError.invalid("Invalid NDEF external type.")
            }
            let payload = try decodeStrictBase64Payload(record.payload)
            return (MobileRawNDEFRecord(tnf: .external, type: typeBytes, identifier: Data(), payload: payload), payload.count)

        default:
            throw MobileNFCValidationError.invalid("Unsupported NDEF record kind for writing.")
        }
    }

    static func decodeReadMessage(
        _ rawRecords: [MobileRawNDEFRecord],
        maxRecords: Int,
        maxRecordBytes: Int
    ) throws -> [MobileNFCRecord] {
        var out: [MobileNFCRecord] = []
        var totalBytes = 0
        for raw in rawRecords {
            if raw.tnf == .empty { continue }
            guard out.count < maxRecords else {
                throw MobileNFCValidationError.invalid("The NFC tag exceeds the requested NDEF record limit.")
            }
            let (decoded, sizeBytes) = try decodeReadRecord(raw, maxRecordBytes: maxRecordBytes)
            totalBytes += sizeBytes
            guard totalBytes <= MobileNFCConstants.maxTotalPayloadBytes else {
                throw MobileNFCValidationError.invalid("The NFC tag exceeds the 16 KiB NDEF payload limit.")
            }
            out.append(decoded)
        }
        return out
    }

    private static func decodeReadRecord(
        _ raw: MobileRawNDEFRecord,
        maxRecordBytes: Int
    ) throws -> (MobileNFCRecord, Int) {
        switch raw.tnf {
        case .wellKnown where raw.type == rtdText:
            return try decodeTextRecord(raw.payload, maxRecordBytes: maxRecordBytes)
        case .wellKnown where raw.type == rtdURI:
            return try decodeWellKnownURI(raw.payload, maxRecordBytes: maxRecordBytes)
        case .absoluteURI:
            return try decodeAbsoluteURI(type: raw.type, payload: raw.payload, maxRecordBytes: maxRecordBytes)
        case .media:
            return try decodeMimeRecord(type: raw.type, payload: raw.payload, maxRecordBytes: maxRecordBytes)
        case .external:
            return try decodeExternalRecord(type: raw.type, payload: raw.payload, maxRecordBytes: maxRecordBytes)
        case .unknown, .wellKnown:
            return try decodeBinaryRecord(kind: "unknown", mimeType: nil, external: nil, payload: raw.payload, maxRecordBytes: maxRecordBytes)
        case .empty, .unchanged:
            throw MobileNFCValidationError.invalid("The NFC tag contains an unsupported NDEF record type.")
        }
    }

    private static func decodeTextRecord(_ payload: Data, maxRecordBytes: Int) throws -> (MobileNFCRecord, Int) {
        guard !payload.isEmpty else {
            throw MobileNFCValidationError.invalid("Truncated NDEF text record.")
        }
        let base = payload.startIndex
        let status = payload[base]
        guard (status & 0x40) == 0 else {
            throw MobileNFCValidationError.invalid("Invalid NDEF text record header.")
        }
        let isUTF16 = (status & 0x80) != 0
        let langLen = Int(status & 0x3F)
        guard 1 + langLen <= payload.count else {
            throw MobileNFCValidationError.invalid("Truncated NDEF text record language.")
        }
        let langSlice = payload.subdata(in: (base + 1)..<(base + 1 + langLen))
        let language = try decodeStrictASCII(langSlice, errorMessage: "Invalid NDEF text language.")
        if !language.isEmpty && !isValidReadLanguageCode(language) {
            throw MobileNFCValidationError.invalid("Invalid NDEF text language code.")
        }
        let textSlice = payload.subdata(in: (base + 1 + langLen)..<payload.endIndex)
        let text: String
        if isUTF16 {
            guard (textSlice.count & 1) == 0 else {
                throw MobileNFCValidationError.invalid("Truncated UTF-16 NDEF text record.")
            }
            guard textSlice.count <= maxRecordBytes * 2 + 2 else {
                throw MobileNFCValidationError.invalid("NDEF text record exceeds byte limit.")
            }
            text = try decodeStrictUTF16(textSlice)
        } else {
            guard textSlice.count <= maxRecordBytes else {
                throw MobileNFCValidationError.invalid("NDEF text record exceeds byte limit.")
            }
            text = try decodeStrictUTF8(textSlice, errorMessage: "Invalid UTF-8 NDEF text payload.")
        }
        guard !text.unicodeScalars.contains("\0") else {
            throw MobileNFCValidationError.invalid("NDEF text record contains NUL bytes.")
        }
        let utf8Bytes = text.utf8.count
        guard utf8Bytes <= maxRecordBytes else {
            throw MobileNFCValidationError.invalid("NDEF text record exceeds byte limit.")
        }
        let record = MobileNFCRecord(kind: "text", text: text, language: language.isEmpty ? nil : language)
        return (record, utf8Bytes)
    }

    private static func decodeWellKnownURI(_ payload: Data, maxRecordBytes: Int) throws -> (MobileNFCRecord, Int) {
        guard !payload.isEmpty else {
            throw MobileNFCValidationError.invalid("Truncated NDEF URI record.")
        }
        let base = payload.startIndex
        let code = Int(payload[base])
        guard code < MobileNFCConstants.uriPrefixes.count else {
            throw MobileNFCValidationError.invalid("Unknown NDEF URI prefix code.")
        }
        let suffixSlice = payload.subdata(in: (base + 1)..<payload.endIndex)
        guard suffixSlice.count <= maxRecordBytes else {
            throw MobileNFCValidationError.invalid("NDEF URI record exceeds byte limit.")
        }
        let suffix = try decodeStrictUTF8(suffixSlice, errorMessage: "Invalid UTF-8 NDEF URI payload.")
        return try validateDecodedURI(MobileNFCConstants.uriPrefixes[code] + suffix, maxRecordBytes: maxRecordBytes)
    }

    private static func decodeAbsoluteURI(type: Data, payload: Data, maxRecordBytes: Int) throws -> (MobileNFCRecord, Int) {
        guard !type.isEmpty, type.count <= maxRecordBytes, payload.count <= maxRecordBytes else {
            throw MobileNFCValidationError.invalid("Invalid or oversized absolute URI NDEF record.")
        }
        let uri = try decodeStrictUTF8(type, errorMessage: "Invalid UTF-8 absolute URI NDEF record.")
        return try validateDecodedURI(uri, maxRecordBytes: maxRecordBytes)
    }

    private static func validateDecodedURI(_ uri: String, maxRecordBytes: Int) throws -> (MobileNFCRecord, Int) {
        guard !uri.isEmpty, !hasControlChar(uri) else {
            throw MobileNFCValidationError.invalid("Invalid NDEF URI record.")
        }
        let utf8Bytes = uri.utf8.count
        guard utf8Bytes <= maxRecordBytes else {
            throw MobileNFCValidationError.invalid("NDEF URI record exceeds byte limit.")
        }
        return (MobileNFCRecord(kind: "uri", uri: uri), utf8Bytes)
    }

    private static func decodeMimeRecord(type: Data, payload: Data, maxRecordBytes: Int) throws -> (MobileNFCRecord, Int) {
        guard !type.isEmpty, type.count <= MobileNFCConstants.maxTypeBytes else {
            throw MobileNFCValidationError.invalid("Invalid NDEF MIME type.")
        }
        let mimeType = try decodeStrictASCII(type, errorMessage: "Invalid NDEF MIME type.")
        guard !hasControlChar(mimeType), isValidMIMEType(mimeType) else {
            throw MobileNFCValidationError.invalid("Malformed NDEF MIME type.")
        }
        return try decodeBinaryRecord(kind: "mime", mimeType: mimeType, external: nil, payload: payload, maxRecordBytes: maxRecordBytes)
    }

    private static func decodeExternalRecord(type: Data, payload: Data, maxRecordBytes: Int) throws -> (MobileNFCRecord, Int) {
        guard !type.isEmpty, type.count <= MobileNFCConstants.maxTypeBytes else {
            throw MobileNFCValidationError.invalid("Invalid NDEF external type.")
        }
        let external = try decodeStrictUTF8(type, errorMessage: "Invalid NDEF external type.")
        guard !external.isEmpty, !hasControlChar(external), external.utf8.count <= MobileNFCConstants.maxTypeBytes else {
            throw MobileNFCValidationError.invalid("Invalid NDEF external type.")
        }
        return try decodeBinaryRecord(kind: "external", mimeType: nil, external: external, payload: payload, maxRecordBytes: maxRecordBytes)
    }

    private static func decodeBinaryRecord(
        kind: String,
        mimeType: String?,
        external: String?,
        payload: Data,
        maxRecordBytes: Int
    ) throws -> (MobileNFCRecord, Int) {
        guard payload.count <= maxRecordBytes else {
            throw MobileNFCValidationError.invalid("NDEF record payload exceeds byte limit.")
        }
        let encoded = payload.isEmpty ? nil : payload.base64EncodedString()
        return (MobileNFCRecord(kind: kind, mimeType: mimeType, external: external, payload: encoded), payload.count)
    }

    private static func decodeStrictBase64Payload(_ raw: String?) throws -> Data {
        guard let encoded = raw, !encoded.isEmpty else { return Data() }
        guard encoded.utf8.count <= MobileNFCConstants.maxBase64PayloadChars,
              (encoded.utf8.count & 3) == 0 else {
            throw MobileNFCValidationError.invalid("Invalid or oversized NDEF binary payload.")
        }
        for byte in encoded.utf8 {
            let valid = (byte >= 0x41 && byte <= 0x5A)
                || (byte >= 0x61 && byte <= 0x7A)
                || (byte >= 0x30 && byte <= 0x39)
                || byte == 0x2B || byte == 0x2F || byte == 0x3D
            guard valid else {
                throw MobileNFCValidationError.invalid("Invalid NDEF base64 payload.")
            }
        }
        guard let decoded = Data(base64Encoded: encoded),
              decoded.count <= MobileNFCConstants.maxRecordBytesLimit else {
            throw MobileNFCValidationError.invalid("NDEF record payload exceeds byte limit.")
        }
        return decoded
    }

    private static func decodeStrictUTF8(_ data: Data, errorMessage: String) throws -> String {
        guard let value = String(data: data, encoding: .utf8) else {
            throw MobileNFCValidationError.invalid(errorMessage)
        }
        return value
    }

    private static func decodeStrictASCII(_ data: Data, errorMessage: String) throws -> String {
        for byte in data where byte > 0x7F {
            throw MobileNFCValidationError.invalid(errorMessage)
        }
        guard let value = String(data: data, encoding: .ascii) else {
            throw MobileNFCValidationError.invalid(errorMessage)
        }
        return value
    }

    private static func decodeStrictUTF16(_ data: Data) throws -> String {
        var offset = 0
        var littleEndian = false
        if data.count >= 2 {
            let b0 = data[data.startIndex]
            let b1 = data[data.startIndex + 1]
            if b0 == 0xFF && b1 == 0xFE {
                littleEndian = true
                offset = 2
            } else if b0 == 0xFE && b1 == 0xFF {
                littleEndian = false
                offset = 2
            }
        }
        var units: [UInt16] = []
        units.reserveCapacity((data.count - offset) / 2)
        var i = data.startIndex + offset
        while i < data.endIndex {
            let b0 = UInt16(data[i])
            let b1 = UInt16(data[i + 1])
            units.append(littleEndian ? (b0 | (b1 << 8)) : ((b0 << 8) | b1))
            i += 2
        }
        var scalars = String.UnicodeScalarView()
        var idx = 0
        while idx < units.count {
            let unit = units[idx]
            if (0xD800...0xDBFF).contains(unit) {
                guard idx + 1 < units.count else {
                    throw MobileNFCValidationError.invalid("Invalid UTF-16 NDEF text payload.")
                }
                let low = units[idx + 1]
                guard (0xDC00...0xDFFF).contains(low) else {
                    throw MobileNFCValidationError.invalid("Invalid UTF-16 NDEF text payload.")
                }
                let combined = 0x10000 + ((UInt32(unit - 0xD800) << 10) | UInt32(low - 0xDC00))
                guard let scalar = UnicodeScalar(combined) else {
                    throw MobileNFCValidationError.invalid("Invalid UTF-16 NDEF text payload.")
                }
                scalars.append(scalar)
                idx += 2
            } else if (0xDC00...0xDFFF).contains(unit) {
                throw MobileNFCValidationError.invalid("Invalid UTF-16 NDEF text payload.")
            } else {
                guard let scalar = UnicodeScalar(unit) else {
                    throw MobileNFCValidationError.invalid("Invalid UTF-16 NDEF text payload.")
                }
                scalars.append(scalar)
                idx += 1
            }
        }
        return String(scalars)
    }

    private static func hasControlChar(_ text: String) -> Bool {
        text.unicodeScalars.contains { CharacterSet.controlCharacters.contains($0) }
    }

    private static func isPrintableASCII(_ s: String) -> Bool {
        !s.isEmpty && s.utf8.allSatisfy { $0 >= 0x20 && $0 <= 0x7E }
    }

    private static func isNonSpacePrintableASCII(_ s: String) -> Bool {
        !s.isEmpty && s.utf8.allSatisfy { $0 >= 0x21 && $0 <= 0x7E }
    }

    private static func isValidReadLanguageCode(_ s: String) -> Bool {
        guard !s.isEmpty, s.utf8.count <= MobileNFCConstants.maxLanguageBytes else { return false }
        return s.utf8.allSatisfy {
            ($0 >= 0x41 && $0 <= 0x5A) || ($0 >= 0x61 && $0 <= 0x7A) || ($0 >= 0x30 && $0 <= 0x39) || $0 == 0x2D
        }
    }

    private static func isValidWriteLanguageCode(_ s: String) -> Bool {
        guard isValidReadLanguageCode(s), let first = s.utf8.first, let last = s.utf8.last else { return false }
        let isAlnum: (UInt8) -> Bool = {
            ($0 >= 0x41 && $0 <= 0x5A) || ($0 >= 0x61 && $0 <= 0x7A) || ($0 >= 0x30 && $0 <= 0x39)
        }
        return isAlnum(first) && isAlnum(last)
    }

    private static func isValidExternalDomain(_ s: String) -> Bool {
        guard !s.isEmpty, let first = s.utf8.first, let last = s.utf8.last else { return false }
        let isAlnum: (UInt8) -> Bool = {
            ($0 >= 0x41 && $0 <= 0x5A) || ($0 >= 0x61 && $0 <= 0x7A) || ($0 >= 0x30 && $0 <= 0x39)
        }
        guard isAlnum(first), isAlnum(last) else { return false }
        return s.utf8.allSatisfy { isAlnum($0) || $0 == 0x2E || $0 == 0x2D }
    }

    private static func isMIMETypeChar(_ b: UInt8) -> Bool {
        (b >= 0x41 && b <= 0x5A)
            || (b >= 0x61 && b <= 0x7A)
            || (b >= 0x30 && b <= 0x39)
            || b == 0x21 || b == 0x23 || b == 0x24 || b == 0x26
            || b == 0x5E || b == 0x5F || b == 0x2E || b == 0x2B || b == 0x2D
    }

    private static func isTSpecial(_ b: UInt8) -> Bool {
        switch b {
        case 0x28, 0x29, 0x3C, 0x3E, 0x40, 0x2C, 0x3B, 0x3A, 0x5C, 0x22, 0x2F, 0x5B, 0x5D, 0x3F, 0x3D:
            // ( ) < > @ , ; : \ " / [ ] ? =
            return true
        default:
            return false
        }
    }

    private static func isRFC2045TokenChar(_ b: UInt8) -> Bool {
        b > 0x20 && b < 0x7F && !isTSpecial(b)
    }

    private static func isMIMESpace(_ b: UInt8) -> Bool {
        b == 0x20 || b == 0x09
    }

    private static func consumeMIMEToken(_ bytes: ArraySlice<UInt8>) -> (String, ArraySlice<UInt8>) {
        var idx = bytes.startIndex
        while idx < bytes.endIndex && isRFC2045TokenChar(bytes[idx]) {
            idx += 1
        }
        guard idx > bytes.startIndex, let token = String(bytes: bytes[bytes.startIndex..<idx], encoding: .ascii) else {
            return ("", bytes)
        }
        return (token, bytes[idx...])
    }

    private static func consumeMIMEValue(_ bytes: ArraySlice<UInt8>) -> (String, ArraySlice<UInt8>)? {
        guard let first = bytes.first else { return nil }
        if first != 0x22 {
            let (token, rest) = consumeMIMEToken(bytes)
            return token.isEmpty ? nil : (token, rest)
        }
        var out: [UInt8] = []
        var idx = bytes.startIndex + 1
        while idx < bytes.endIndex {
            let b = bytes[idx]
            if b == 0x22 {
                guard let decoded = String(bytes: out, encoding: .ascii) else { return nil }
                return (decoded, bytes[(idx + 1)...])
            }
            if b == 0x5C && idx + 1 < bytes.endIndex && isTSpecial(bytes[idx + 1]) {
                out.append(bytes[idx + 1])
                idx += 2
                continue
            }
            if b == 0x0D || b == 0x0A { return nil }
            out.append(b)
            idx += 1
        }
        return nil
    }

    /// Matches Go's device/nfc mimeTypePattern AND mime.ParseMediaType parameter rules.
    static func isValidMIMEType(_ s: String) -> Bool {
        let allBytes = Array(s.utf8)
        guard !allBytes.isEmpty else { return false }
        let semiIndex = allBytes.firstIndex(of: 0x3B) ?? allBytes.endIndex
        let baseSlice = allBytes[..<semiIndex]
        let slashIndices = baseSlice.indices.filter { baseSlice[$0] == 0x2F }
        guard slashIndices.count == 1 else { return false }
        let slash = slashIndices[0]
        let typePart = baseSlice[..<slash]
        let subtypePart = baseSlice[(slash + 1)...]
        guard !typePart.isEmpty, !subtypePart.isEmpty,
              typePart.allSatisfy(isMIMETypeChar),
              subtypePart.allSatisfy(isMIMETypeChar) else { return false }
        var rest = allBytes[semiIndex...]
        var seen: [String: String] = [:]
        while !rest.isEmpty {
            rest = rest.drop(while: isMIMESpace)
            if rest.isEmpty { break }
            guard rest.first == 0x3B else { return false }
            let afterSemi = rest.dropFirst().drop(while: isMIMESpace)
            if afterSemi.isEmpty { break }
            let (rawKey, afterKey) = consumeMIMEToken(afterSemi)
            guard !rawKey.isEmpty else { return false }
            let key = rawKey.lowercased()
            let afterKeySpace = afterKey.drop(while: isMIMESpace)
            guard afterKeySpace.first == 0x3D else { return false }
            let afterEq = afterKeySpace.dropFirst().drop(while: isMIMESpace)
            guard let (value, nextRest) = consumeMIMEValue(afterEq) else { return false }
            if let existing = seen[key], existing != value { return false }
            seen[key] = value
            rest = nextRest
        }
        return true
    }
}

enum MobileNFCEnvironment {
    static let infoOptInKey = "GofastrNFC"
    static let usageDescriptionKey = "NFCReaderUsageDescription"
    static let entitlementFormatsKey = "com.apple.developer.nfc.readersession.formats"
    static let requiredFormat = "NDEF"

    /// Checks embedded.mobileprovision when present. App Store builds omit the
    /// provisioning profile at install time, so a nil profile returns true and
    /// relies on CoreNFC's runtime entitlement enforcement.
    static func isEntitlementAllowed(profileData: Data?) -> Bool {
        guard let profileData else { return true }
        guard profileData.count <= 4_194_304,
              let start = profileData.range(of: Data("<?xml".utf8)),
              let end = profileData.range(of: Data("</plist>".utf8), in: start.lowerBound..<profileData.endIndex),
              let root = try? PropertyListSerialization.propertyList(
                  from: profileData[start.lowerBound..<end.upperBound],
                  format: nil
              ) as? [String: Any],
              let entitlements = root["Entitlements"] as? [String: Any],
              let formats = entitlements[entitlementFormatsKey] as? [String] else {
            return false
        }
        return formats.contains(requiredFormat)
    }

    static func advertisedOperations(
        optIn: Bool,
        usageDescription: String?,
        hardwareAvailable: Bool,
        entitlementAllowed: Bool
    ) -> [String] {
        guard optIn,
              usageDescription?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false,
              hardwareAvailable,
              entitlementAllowed else {
            return []
        }
        return MobileNFCConstants.operations
    }

    static var bundleOptIn: Bool {
        Bundle.main.object(forInfoDictionaryKey: infoOptInKey) as? Bool == true
    }

    static var bundleUsageDescription: String? {
        Bundle.main.object(forInfoDictionaryKey: usageDescriptionKey) as? String
    }

    static var bundleProfileData: Data? {
        guard let url = Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision") else {
            return nil
        }
        return try? Data(contentsOf: url)
    }

    static var hardwareAvailable: Bool {
        #if canImport(CoreNFC) && os(iOS) && !targetEnvironment(macCatalyst)
        #if targetEnvironment(simulator)
        return false
        #else
        return NFCNDEFReaderSession.readingAvailable
        #endif
        #else
        return false
        #endif
    }

    static var advertisedOperations: [String] {
        advertisedOperations(
            optIn: bundleOptIn,
            usageDescription: bundleUsageDescription,
            hardwareAvailable: hardwareAvailable,
            entitlementAllowed: isEntitlementAllowed(profileData: bundleProfileData)
        )
    }

    static var isAvailable: Bool {
        !advertisedOperations.isEmpty
    }
}

/// Thread-safe retirement fence shared between main-thread lifecycle calls and
/// CoreNFC's serial delegate queue. Prevents tag I/O after retirement and
/// guarantees single settlement.
final class MobileNFCFlight {
    private let lock = NSLock()
    private var retiredFlag = false
    private var settledFlag = false

    var isRetired: Bool {
        lock.lock()
        defer { lock.unlock() }
        return retiredFlag
    }

    /// Marks the flight retired. Returns true on the first call only.
    @discardableResult
    func retire() -> Bool {
        lock.lock()
        defer { lock.unlock() }
        if retiredFlag { return false }
        retiredFlag = true
        return true
    }

    /// Claims the single settlement slot. Returns true on the first call only.
    func claimSettlement() -> Bool {
        lock.lock()
        defer { lock.unlock() }
        if settledFlag { return false }
        retiredFlag = true
        settledFlag = true
        return true
    }
}

protocol MobileNFCSessionHandle: AnyObject {
    func invalidate(errorMessage: String?)
}

enum MobileNFCPreparedOperation: Equatable {
    case read(maxRecords: Int, maxRecordBytes: Int)
    case write(MobileNFCPreparedWrite)

    var isWrite: Bool {
        if case .write = self { return true }
        return false
    }
}

protocol MobileNFCProvider: AnyObject {
    var isAvailable: Bool { get }
    func startSession(
        operation: MobileNFCPreparedOperation,
        flight: MobileNFCFlight,
        completion: @escaping (MobileServiceResult) -> Void
    ) -> MobileNFCSessionHandle?
}

final class MobileNFCController {
    private let provider: MobileNFCProvider
    private let scheduleTimeout: (_ milliseconds: Int, _ action: @escaping () -> Void) -> (() -> Void)
    private var activeFlight: MobileNFCFlight?
    private var activeSession: MobileNFCSessionHandle?
    private var activeIsWrite = false
    private var cancelTimeout: (() -> Void)?
    private var activeCompletion: ((MobileServiceResult) -> Void)?

    init(
        provider: MobileNFCProvider,
        scheduleTimeout: @escaping (_ milliseconds: Int, _ action: @escaping () -> Void) -> (() -> Void) = MobileNFCController.defaultScheduleTimeout
    ) {
        self.provider = provider
        self.scheduleTimeout = scheduleTimeout
    }

    deinit {
        if let flight = activeFlight {
            flight.retire()
            activeSession?.invalidate(errorMessage: nil)
        }
        cancelTimeout?()
    }

    var isActive: Bool { activeFlight != nil }

    func perform(
        _ request: MobileNFCRequest,
        nativeServices: Bool,
        admittedAction: Bool,
        isForegroundActive: Bool,
        onWillPresent: () -> Void = {},
        completion: @escaping (MobileServiceResult) -> Void
    ) {
        guard nativeServices else {
            completion(MobileServiceResult(status: "unsupported", message: "NFC tag operations require the native iOS renderer."))
            return
        }
        guard provider.isAvailable else {
            completion(MobileServiceResult(status: "unsupported", message: "NFC tag operations are unavailable on this build or device."))
            return
        }
        guard activeFlight == nil else {
            completion(MobileServiceResult(status: "failed", message: "An NFC tag operation is already running."))
            return
        }
        let prepared: MobileNFCPreparedOperation
        do {
            try request.validate()
            if request.isWrite {
                let encoded = try MobileNFCCodec.encodeWriteMessage(request.records ?? [])
                prepared = .write(encoded)
            } else {
                prepared = .read(maxRecords: request.effectiveMaxRecords, maxRecordBytes: request.effectiveMaxRecordBytes)
            }
        } catch let error as MobileServiceFailure where error == .unsupported {
            completion(MobileServiceResult(status: "unsupported", message: "This NFC operation is unsupported."))
            return
        } catch {
            completion(MobileServiceResult(status: "failed", message: error.localizedDescription))
            return
        }
        guard admittedAction && isForegroundActive else {
            completion(Self.cancelledResult(isWrite: prepared.isWrite))
            return
        }

        onWillPresent()

        let flight = MobileNFCFlight()
        activeFlight = flight
        activeIsWrite = prepared.isWrite
        activeCompletion = completion

        let timeoutMillis = request.effectiveTimeoutMillis
        cancelTimeout = scheduleTimeout(timeoutMillis) { [weak self] in
            self?.timeout(flight: flight)
        }

        let handle = provider.startSession(operation: prepared, flight: flight) { [weak self] result in
            if Thread.isMainThread {
                self?.settle(flight: flight, result: result)
            } else {
                DispatchQueue.main.async { [weak self] in
                    self?.settle(flight: flight, result: result)
                }
            }
        }
        guard activeFlight === flight else {
            handle?.invalidate(errorMessage: nil)
            return
        }
        if let handle {
            activeSession = handle
        } else {
            settle(
                flight: flight,
                result: MobileServiceResult(
                    status: "unsupported",
                    message: "NFC tag operations are unavailable on this build or device."
                )
            )
        }
    }

    func cancel() {
        guard let flight = activeFlight else { return }
        let result = Self.cancelledResult(isWrite: activeIsWrite)
        flight.retire()
        activeSession?.invalidate(errorMessage: nil)
        settle(flight: flight, result: result)
    }

    private func timeout(flight: MobileNFCFlight) {
        guard activeFlight === flight else { return }
        let message = activeIsWrite ? "NFC tag write timed out." : "NFC tag read timed out."
        flight.retire()
        activeSession?.invalidate(errorMessage: message)
        settle(flight: flight, result: MobileServiceResult(status: "cancelled", message: message))
    }

    private func settle(flight: MobileNFCFlight, result: MobileServiceResult) {
        guard activeFlight === flight, flight.claimSettlement() else { return }
        let finishTimer = cancelTimeout
        cancelTimeout = nil
        finishTimer?()
        activeFlight = nil
        activeSession = nil
        activeIsWrite = false
        let completion = activeCompletion
        activeCompletion = nil
        completion?(result)
    }

    private static func cancelledResult(isWrite: Bool) -> MobileServiceResult {
        MobileServiceResult(status: "cancelled", message: isWrite ? "NFC tag write cancelled." : "NFC tag read cancelled.")
    }

    private static func defaultScheduleTimeout(_ milliseconds: Int, action: @escaping () -> Void) -> (() -> Void) {
        let work = DispatchWorkItem(block: action)
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(milliseconds), execute: work)
        return { work.cancel() }
    }
}

#if canImport(CoreNFC) && os(iOS) && !targetEnvironment(macCatalyst)
import CoreNFC

final class GofastrCoreNFCProvider: MobileNFCProvider {
    private final class SessionAdapter: NSObject, NFCNDEFReaderSessionDelegate, MobileNFCSessionHandle {
        private let operation: MobileNFCPreparedOperation
        private let flight: MobileNFCFlight
        private let completion: (MobileServiceResult) -> Void
        private let sessionLock = NSLock()
        private var session: NFCNDEFReaderSession?
        private var ioStarted = false

        init(
            operation: MobileNFCPreparedOperation,
            flight: MobileNFCFlight,
            completion: @escaping (MobileServiceResult) -> Void
        ) {
            self.operation = operation
            self.flight = flight
            self.completion = completion
        }

        private func setSession(_ value: NFCNDEFReaderSession?) {
            sessionLock.lock()
            session = value
            sessionLock.unlock()
        }

        private func takeSession() -> NFCNDEFReaderSession? {
            sessionLock.lock()
            defer { sessionLock.unlock() }
            let current = session
            session = nil
            return current
        }

        func start() -> Bool {
            guard !flight.isRetired else { return false }
            let readerSession = NFCNDEFReaderSession(delegate: self, queue: nil, invalidateAfterFirstRead: false)
            readerSession.alertMessage = operation.isWrite
                ? "Hold a writable NFC tag near this device."
                : "Hold an NFC tag near this device."
            setSession(readerSession)
            readerSession.begin()
            return true
        }

        func invalidate(errorMessage: String?) {
            guard let session = takeSession() else { return }
            if let errorMessage, !errorMessage.isEmpty {
                session.invalidate(errorMessage: errorMessage)
            } else {
                session.invalidate()
            }
        }

        func readerSessionDidBecomeActive(_ session: NFCNDEFReaderSession) {
            // CoreNFC requires this delegate callback to acknowledge session activation.
        }

        func readerSession(_ session: NFCNDEFReaderSession, didDetectNDEFs messages: [NFCNDEFMessage]) {
            guard !flight.isRetired, !ioStarted else { return }
            guard case .read(let maxRecords, let maxRecordBytes) = operation else { return }
            ioStarted = true
            let raw = (messages.first?.records ?? []).map(Self.toRawRecord)
            finishRead(session: session, rawRecords: raw, maxRecords: maxRecords, maxRecordBytes: maxRecordBytes)
        }

        func readerSession(_ session: NFCNDEFReaderSession, didDetect tags: [NFCNDEFTag]) {
            guard !flight.isRetired, !ioStarted else { return }
            if tags.count > 1 {
                session.alertMessage = "More than one NFC tag detected. Hold a single tag near this device."
                session.restartPolling()
                return
            }
            guard let tag = tags.first else {
                finishFailure(session: session, status: "failed", message: "No NFC tag was detected.")
                return
            }
            ioStarted = true
            session.connect(to: tag) { [weak self] error in
                guard let self, !self.flight.isRetired else { return }
                if error != nil {
                    self.finishFailure(session: session, status: "failed", message: "Could not connect to the NFC tag.")
                    return
                }
                tag.queryNDEFStatus { [weak self] status, capacity, error in
                    guard let self, !self.flight.isRetired else { return }
                    if error != nil {
                        self.finishFailure(session: session, status: "failed", message: "Could not inspect the NFC tag.")
                        return
                    }
                    switch self.operation {
                    case .read(let maxRecords, let maxRecordBytes):
                        self.performRead(session: session, tag: tag, status: status, maxRecords: maxRecords, maxRecordBytes: maxRecordBytes)
                    case .write(let prepared):
                        self.performWrite(session: session, tag: tag, status: status, capacity: capacity, prepared: prepared)
                    }
                }
            }
        }

        func readerSession(_ session: NFCNDEFReaderSession, didInvalidateWithError error: Error) {
            _ = takeSession()
            guard !flight.isRetired else { return }
            let result = Self.mapInvalidationError(error, isWrite: operation.isWrite)
            flight.retire()
            completion(result)
        }

        private func performRead(
            session: NFCNDEFReaderSession,
            tag: NFCNDEFTag,
            status: NFCNDEFStatus,
            maxRecords: Int,
            maxRecordBytes: Int
        ) {
            switch status {
            case .notSupported:
                finishFailure(session: session, status: "failed", message: "The tag does not support NDEF.")
            case .readOnly, .readWrite:
                tag.readNDEF { [weak self] message, error in
                    guard let self, !self.flight.isRetired else { return }
                    if let error {
                        if let nfcError = error as? NFCReaderError,
                           nfcError.code == .ndefReaderSessionErrorZeroLengthMessage {
                            self.finishRead(session: session, rawRecords: [], maxRecords: maxRecords, maxRecordBytes: maxRecordBytes)
                            return
                        }
                        self.finishFailure(session: session, status: "failed", message: "Could not read NDEF data from the NFC tag.")
                        return
                    }
                    let raw = (message?.records ?? []).map(Self.toRawRecord)
                    self.finishRead(session: session, rawRecords: raw, maxRecords: maxRecords, maxRecordBytes: maxRecordBytes)
                }
            @unknown default:
                finishFailure(session: session, status: "failed", message: "The tag does not support NDEF.")
            }
        }

        private func performWrite(
            session: NFCNDEFReaderSession,
            tag: NFCNDEFTag,
            status: NFCNDEFStatus,
            capacity: Int,
            prepared: MobileNFCPreparedWrite
        ) {
            switch status {
            case .notSupported:
                finishFailure(session: session, status: "unsupported", message: "Tag does not support NDEF writing.")
            case .readOnly:
                finishFailure(session: session, status: "failed", message: "The NFC tag is read-only.")
            case .readWrite:
                let payloads = prepared.records.map(Self.toCoreNFCPayload)
                let message = NFCNDEFMessage(records: payloads)
                let wireLength = message.length
                guard wireLength >= 1, wireLength <= MobileNFCConstants.maxEncodedMessageBytes else {
                    finishFailure(session: session, status: "failed", message: "Encoded NDEF message exceeds size limit.")
                    return
                }
                guard capacity >= wireLength else {
                    finishFailure(session: session, status: "failed", message: "The NDEF message exceeds the NFC tag's capacity.")
                    return
                }
                // Standard non-destructive NDEF write only; never invoke tag.writeLock.
                tag.writeNDEF(message) { [weak self] error in
                    guard let self, !self.flight.isRetired else { return }
                    if error != nil {
                        self.finishFailure(session: session, status: "failed", message: "Could not write NDEF data to the NFC tag.")
                        return
                    }
                    self.flight.retire()
                    _ = self.takeSession()
                    session.alertMessage = "NFC tag written."
                    session.invalidate()
                    let payload = MobileNFCResult(
                        tagId: nil,
                        recordCount: prepared.recordCount,
                        bytesWritten: wireLength,
                        formatted: false
                    )
                    self.completion(MobileServiceResult(status: "completed", nfc: payload))
                }
            @unknown default:
                finishFailure(session: session, status: "unsupported", message: "Tag does not support NDEF writing.")
            }
        }

        private func finishRead(
            session: NFCNDEFReaderSession,
            rawRecords: [MobileRawNDEFRecord],
            maxRecords: Int,
            maxRecordBytes: Int
        ) {
            do {
                let decoded = try MobileNFCCodec.decodeReadMessage(
                    rawRecords,
                    maxRecords: maxRecords,
                    maxRecordBytes: maxRecordBytes
                )
                flight.retire()
                _ = takeSession()
                session.alertMessage = "NFC tag read."
                session.invalidate()
                completion(MobileServiceResult(status: "completed", nfc: MobileNFCResult(tagId: nil, records: decoded)))
            } catch {
                finishFailure(session: session, status: "failed", message: error.localizedDescription)
            }
        }

        private func finishFailure(session: NFCNDEFReaderSession, status: String, message: String) {
            flight.retire()
            _ = takeSession()
            session.invalidate(errorMessage: message)
            completion(MobileServiceResult(status: status, message: message))
        }

        private static func toRawRecord(_ payload: NFCNDEFPayload) -> MobileRawNDEFRecord {
            let tnf: MobileNDEFTypeNameFormat
            switch payload.typeNameFormat {
            case .empty: tnf = .empty
            case .nfcWellKnown: tnf = .wellKnown
            case .media: tnf = .media
            case .absoluteURI: tnf = .absoluteURI
            case .nfcExternal: tnf = .external
            case .unknown: tnf = .unknown
            case .unchanged: tnf = .unchanged
            @unknown default: tnf = .unchanged
            }
            return MobileRawNDEFRecord(
                tnf: tnf,
                type: payload.type,
                identifier: payload.identifier,
                payload: payload.payload
            )
        }

        private static func toCoreNFCPayload(_ raw: MobileRawNDEFRecord) -> NFCNDEFPayload {
            let tnf: NFCTypeNameFormat
            switch raw.tnf {
            case .empty: tnf = .empty
            case .wellKnown: tnf = .nfcWellKnown
            case .media: tnf = .media
            case .absoluteURI: tnf = .absoluteURI
            case .external: tnf = .nfcExternal
            case .unknown: tnf = .unknown
            case .unchanged: tnf = .unchanged
            }
            return NFCNDEFPayload(format: tnf, type: raw.type, identifier: raw.identifier, payload: raw.payload)
        }

        private static func mapInvalidationError(_ error: Error, isWrite: Bool) -> MobileServiceResult {
            if let nfcError = error as? NFCReaderError {
                switch nfcError.code {
                case .readerSessionInvalidationErrorUserCanceled:
                    return MobileServiceResult(status: "cancelled", message: isWrite ? "NFC tag write cancelled." : "NFC tag read cancelled.")
                case .readerSessionInvalidationErrorSessionTimeout:
                    return MobileServiceResult(status: "cancelled", message: isWrite ? "NFC tag write timed out." : "NFC tag read timed out.")
                case .readerErrorUnsupportedFeature, .readerErrorSecurityViolation:
                    return MobileServiceResult(status: "unsupported", message: "NFC tag operations are unavailable on this build or device.")
                case .readerSessionInvalidationErrorSystemIsBusy:
                    return MobileServiceResult(status: "failed", message: "NFC reader is busy.")
                default:
                    return MobileServiceResult(status: "failed", message: isWrite ? "NFC tag write could not complete." : "NFC tag read could not complete.")
                }
            }
            return MobileServiceResult(status: "failed", message: isWrite ? "NFC tag write could not complete." : "NFC tag read could not complete.")
        }
    }

    var isAvailable: Bool { MobileNFCEnvironment.isAvailable }

    func startSession(
        operation: MobileNFCPreparedOperation,
        flight: MobileNFCFlight,
        completion: @escaping (MobileServiceResult) -> Void
    ) -> MobileNFCSessionHandle? {
        guard isAvailable else { return nil }
        let adapter = SessionAdapter(operation: operation, flight: flight, completion: completion)
        guard adapter.start() else { return nil }
        return adapter
    }
}
#else
final class GofastrCoreNFCProvider: MobileNFCProvider {
    var isAvailable: Bool { false }

    func startSession(
        operation: MobileNFCPreparedOperation,
        flight: MobileNFCFlight,
        completion: @escaping (MobileServiceResult) -> Void
    ) -> MobileNFCSessionHandle? {
        nil
    }
}
#endif
