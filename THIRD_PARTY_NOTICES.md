# Third-Party Notices

Docker Ops Tool redistributes the following browser assets under `web/static/vendor/`.

| Component | Version | License | Copyright and upstream |
| --- | --- | --- | --- |
| Vue.js | 3.5.13 | MIT | Copyright (c) 2018-present, Yuxi (Evan) You and Vue contributors; <https://github.com/vuejs/core> |
| Element Plus | 2.14.9 | MIT | Copyright (c) 2020-PRESENT Element Plus; <https://github.com/element-plus/element-plus> |
| xterm.js | 5.5.0 | MIT | Copyright (c) 2017-2019, The xterm.js authors; Copyright (c) 2014-2016, SourceLair Private Company; Copyright (c) 2012-2013, Christopher Jeffrey; <https://github.com/xtermjs/xterm.js> |
| @xterm/addon-fit | 0.10.0 | MIT | Copyright (c) The xterm.js authors; <https://github.com/xtermjs/xterm.js> |

The Element Plus CSS and Chinese locale bundles are part of the Element Plus distribution.

## MIT License

The following license applies to the bundled frontend assets listed above:

```text
Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.
```

## Go dependencies

Go module dependencies are not vendored in this repository. They are resolved from the versions recorded in `go.mod` and `go.sum`; refer to each module's repository for its license. If you distribute a compiled binary, include the license notices required by the modules you distribute.
