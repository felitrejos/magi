import Foundation

enum SSHConfig {
    private static let codeHosts = ["github.com", "gitlab.com", "bitbucket.org", "codeberg.org", "dev.azure.com"]
    private static let privateDomains = [".local", ".lan", ".home", ".home.arpa", ".internal", ".ts.net"]

    static func machines(in file: URL = .homeDirectory.appending(path: ".ssh/config")) -> [String] {
        var hosts: [(name: String, address: String?)] = []
        for (key, values) in lines(of: file, depth: 0) {
            switch key {
            case "host":
                hosts.append((values.first { !$0.contains(where: "*?!".contains) } ?? "", nil))
            case "match":
                hosts.append(("", nil))
            case "hostname" where hosts.last?.address == nil && !hosts.isEmpty:
                hosts[hosts.count - 1].address = values.first
            default:
                continue
            }
        }
        let machines = hosts.map { (name: $0.name, address: ($0.address ?? $0.name).lowercased()) }
            .filter { !$0.name.isEmpty && !codeHosts.contains(where: $0.address.hasSuffix) }
        return (machines.filter { isPrivate($0.address) } + machines.filter { !isPrivate($0.address) }).map(\.name)
    }

    private static func isPrivate(_ address: String) -> Bool {
        let isIP = address.contains(":") || address.allSatisfy { $0.isNumber || $0 == "." }
        return isIP || !address.contains(".") || privateDomains.contains(where: address.hasSuffix)
    }

    private static func lines(of file: URL, depth: Int) -> [(key: String, values: [String])] {
        guard depth < 4, let text = try? String(contentsOf: file, encoding: .utf8) else { return [] }
        return text.split(whereSeparator: \.isNewline).flatMap { line -> [(key: String, values: [String])] in
            let words = line.split { $0.isWhitespace || $0 == "=" }.map { $0.trimmingCharacters(in: ["\""]) }
            guard let key = words.first?.lowercased(), !key.hasPrefix("#") else { return [] }
            guard key == "include" else { return [(key, Array(words.dropFirst()))] }
            return words.dropFirst().flatMap(files).flatMap { lines(of: $0, depth: depth + 1) }
        }
    }

    private static func files(matching pattern: String) -> [URL] {
        let path = pattern.hasPrefix("/") || pattern.hasPrefix("~") ? pattern : "~/.ssh/" + pattern
        var found = glob_t()
        defer { globfree(&found) }
        guard glob(path, GLOB_TILDE, nil, &found) == 0 else { return [] }
        return (0..<Int(found.gl_pathc)).compactMap { found.gl_pathv[$0].map { URL(filePath: String(cString: $0)) } }
    }
}
