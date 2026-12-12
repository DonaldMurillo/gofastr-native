import Foundation

enum MobileWebURL {
    static func parse(_ value: String) -> URLComponents? {
        guard value.utf8.count <= 2048, !value.contains("\\"),
              !value.unicodeScalars.contains(where: { $0.properties.isWhitespace || CharacterSet.controlCharacters.contains($0) }),
              value.range(of: "%(?![a-fA-F0-9]{2})", options: .regularExpression) == nil,
              let parts = URLComponents(string: value), let scheme = parts.scheme?.lowercased(),
              scheme == "http" || scheme == "https", parts.user == nil, parts.password == nil,
              let host = parts.encodedHost, validHost(host), let separator = value.range(of: "://") else { return nil }
        // Foundation can repair invalid URL text and convert host spellings.
        // Match the original authority so only a literal host and optional port pass.
        let authority = value[separator.upperBound...].prefix { !"/?#".contains($0) }
        guard authority.hasPrefix(host) else { return nil }
        let suffix = authority.dropFirst(host.count)
        if !suffix.isEmpty {
            guard suffix.first == ":", suffix.dropFirst().utf8.allSatisfy({ (48...57).contains($0) }),
                  let port = parts.port, (1...65535).contains(port) else { return nil }
        }
        return parts
    }

    private static func validHost(_ host: String) -> Bool {
        if host.hasPrefix("[") && host.hasSuffix("]") {
            var address = in6_addr()
            return inet_pton(AF_INET6, String(host.dropFirst().dropLast()), &address) == 1
        }
        var address = in_addr()
        if inet_pton(AF_INET, host, &address) == 1 { return true }
        let domain = host.hasSuffix(".") ? host.dropLast() : Substring(host)
        let labels = domain.split(separator: ".", omittingEmptySubsequences: false)
        return domain.utf8.count <= 253 && !labels.isEmpty
            && (labels.count == 1 || labels.last?.utf8.first.map { !(48...57).contains($0) } == true)
            && labels.allSatisfy { $0.range(of: "^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$", options: .regularExpression) != nil }
    }
}

struct MobileOpenURLRequest: Codable {
    let url: String

    func validate() throws {
        guard MobileWebURL.parse(url)?.url != nil else { throw MobileServiceFailure.invalid }
    }

    func perform(open: (URL, @escaping (Bool) -> Void) -> Void, completion: @escaping (MobileServiceResult) -> Void) {
        guard let target = MobileWebURL.parse(url)?.url else {
            completion(MobileServiceResult(status: "failed", message: "The web URL is invalid."))
            return
        }
        open(target) { accepted in
            completion(accepted ? MobileServiceResult(status: "completed", message: "Link handed off to iOS.")
                : MobileServiceResult(status: "failed", message: "iOS could not open this web URL."))
        }
    }
}

enum MobileUniversalLink {
    static func open(_ activity: NSUserActivity, allowedHosts: [String], route: (String) -> Bool) -> Bool {
        guard !allowedHosts.isEmpty, activity.activityType == NSUserActivityTypeBrowsingWeb,
              let url = activity.webpageURL, url.baseURL == nil,
              let parts = MobileWebURL.parse(url.absoluteString), let host = parts.encodedHost?.lowercased(),
              allowedHosts.contains(host), parts.port == nil || parts.port == (parts.scheme?.lowercased() == "https" ? 443 : 80)
        else { return false }
        let path = parts.percentEncodedPath.isEmpty ? "/" : parts.percentEncodedPath
        guard let local = MobileLocalRoute.validate(path + (parts.percentEncodedQuery.map { "?" + $0 } ?? "")) else { return false }
        return route(local)
    }
}

enum MobileRichTextLinkGuard {
    static func validatedURL(_ url: URL) -> URL? {
        guard url.baseURL == nil else { return nil }
        return MobileWebURL.parse(url.absoluteString)?.url
    }

    @discardableResult
    static func open(_ url: URL, using opener: (URL) -> Bool) -> Bool {
        guard let safeURL = validatedURL(url) else { return false }
        return opener(safeURL)
    }
}
