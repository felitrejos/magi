import Foundation
import Testing

struct SSHConfigTests {
    @Test func listsMachinesWithTheOnesOnPrivateAddressesFirst() throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: "ssh-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        try "Host pi\n".write(to: folder.appending(path: "home.conf"), atomically: true, encoding: .utf8)
        let config = """
        Host lab
          HostName lab.school.edu
        Include \(folder.path)/*.conf
        host "studio" desk
          HostName=studio.example.ts.net
        Host work-repos
          HostName github.com
        Host * !old
          User sam
        # Host gone
        Match host nas
          HostName nas.example.com
        """
        let file = folder.appending(path: "config")
        try config.write(to: file, atomically: true, encoding: .utf8)
        #expect(SSHConfig.machines(in: file) == ["pi", "studio", "lab"])
    }
}
