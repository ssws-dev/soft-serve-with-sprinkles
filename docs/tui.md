# The Soft Serve TUI

![The terminal UI over SSH, listing repositories with their clone commands](img/tui-home.png)

![A repository's commits in the terminal UI, with the CI result on each](img/tui-commits.png)

![The stats tab: languages and commit activity](img/tui-stats.png)

Soft Serve TUI is mainly used to browse repos over SSH. You can also use it to
browse local repositories with `soft browse` or running `soft` within a Git
repository.

```sh
ssh localhost -p 23231
```

It's also possible to “link” to a specific repo:

```sh
ssh -p 23231 localhost -t soft-serve
```

You can copy text to your clipboard over SSH. For instance, you can press
<kbd>c</kbd> on the highlighted repo in the menu to copy the clone command
[^osc52].

[^osc52]:
    Copying over SSH depends on your terminal support of OSC52. Refer to
    [go-osc52](https://github.com/aymanbagabas/go-osc52) for more information.

[Back to the README](../README.md)
