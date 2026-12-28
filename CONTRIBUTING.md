# Contributing

Bug reports and pull requests are welcome.

```bash
git clone https://github.com/rikiisworking/fsearch && cd fsearch
make build   # bin/fsearch
make test    # all tests, race detector on
make lint    # needs golangci-lint v2
```

For a pull request:

- Add a test that fails without your change.
- Run `make fuzz` if you touched the file scanner, and `make bench` if speed could change.
- If you change a flag, update `--help`, the README and `docs/fsearch.1` together.

[docs/architecture.md](docs/architecture.md) explains how the code fits together. For a
larger change, please open an issue first.
