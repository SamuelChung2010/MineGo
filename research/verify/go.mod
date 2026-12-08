module minego.local/verify

go 1.24

require github.com/syaniclauncher/minecraft-lib-golang v0.0.0

// The library is evaluated from the local, unmodified clone.
replace github.com/syaniclauncher/minecraft-lib-golang => ../upstream/minecraft-lib-golang
