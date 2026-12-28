# dbenc

`dbenc.Load` keeps the existing database configuration API. Plain INI files
and the historical `FFFFFFFF` encrypted format are supported:

```go
conf, err := dbenc.Load(ctx, "/etc/myapp/db.ini")
```

The legacy decryptor is loaded from an embedded platform library. The Go
package continues to read the file and parse INI content, while the native
library performs the decryption. The repository contains only the four
runtime libraries required by supported macOS and Linux architectures. Native
implementation sources are maintained separately from this repository.
