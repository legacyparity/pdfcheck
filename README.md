# pdfcheck: can a screen reader read this PDF?

[![Tests](https://github.com/legacyparity/pdfcheck/actions/workflows/test.yml/badge.svg)](https://github.com/legacyparity/pdfcheck/actions/workflows/test.yml)

An accessibility checker for PDFs, written in Go. It tests a file against all 106 machine-checkable rules
of PDF/UA-1 (ISO 14289-1), the international standard for accessible PDFs, and gives the same verdicts as
[veraPDF](https://verapdf.org) on all 297 of veraPDF's own PDF/UA-1 test files.

**[Try it in your browser](https://legacyparity.com/pdf-check)**: free, nothing to install, and your file
never leaves your computer.

[![The checker on legacyparity.com: problems in plain words, with the pages they are on](docs/pdf-check.png)](https://legacyparity.com/pdf-check)

- One small program, no Java, no dependencies beyond Go's standard library
- Command line for Windows, Linux and macOS, Go package, or WebAssembly in a web page
- Every finding says which rule, how often and on which pages
- 1,000 statements in one file (2,000 pages) take about 4 seconds, where veraPDF took 24 on the same computer

## Your PDFs do not pass?

Checking is the easy part. **[Legacy Parity](https://legacyparity.com)** makes them pass:

- **[Accessible bills and statements](https://legacyparity.com/accessible-statements)**: we turn the PDF or
  AFP your systems already produce into tagged PDFs that screen readers can read, and prove that nothing on
  the page was lost. No change to the system that makes them. Ask for a
  [free sample made from one of your layouts](https://legacyparity.com/contact).
- **[Legacy modernization](https://legacyparity.com/services)**: COBOL, older Java and .NET moved to AWS one
  tested piece at a time, the way this program was built. The old system stays the referee until every
  difference is explained: [how that worked here](https://legacyparity.com/pdf-check-story), and
  [on a COBOL mainframe application](https://legacyparity.com/carddemo).

## Use it

```sh
go install github.com/legacyparity/pdfcheck/cmd/pdfcheck@latest

pdfcheck -flavour ua1 statement.pdf          # what failed; exit code 1 when something did
pdfcheck -flavour ua1 -json out.json folder  # every PDF in a folder, with pages, as JSON
```

In a build pipeline the exit code stops a release that would ship a PDF nobody can listen to.

From Go:

```go
import (
	"github.com/legacyparity/pdfcheck/pdfcheck"
	"github.com/legacyparity/pdfcheck/pdfcheck/ua1rules"
	"github.com/legacyparity/pdfcheck/pdfread"
)

f, err := pdfread.Open(data)          // the bytes of a PDF
profile, err := ua1rules.Profile()    // the PDF/UA-1 rules, built in
result := pdfcheck.Check(profile, f)  // result.Rules: status, count and pages of each
```

For a web page, see [cmd/pdfcheckwasm](cmd/pdfcheckwasm/main.go).

## What a passing file means

It passes the tests a program can make. That is necessary, not sufficient: only a person can tell whether a
picture's description is right or the reading order makes sense. It is not a legal opinion on the ADA,
Section 508 or any other law.

The program can also read veraPDF's PDF/A rules from a veraPDF install (`-flavour 2a`). Those are only
partly covered, and every result says how many rules were not checked.

## How we know it is right

This is an independent program, not a translation: veraPDF's source code was not used. The rules are
veraPDF's published rule file; behaviour they leave open was learned by giving both programs the same files.

| Files | Same verdict on every rule |
|---|---|
| veraPDF's own PDF/UA-1 test files | 297 of 297 |
| Invented files kept here as tests: tables, forms, notes, media, fonts | 220 of 220 |

Compared with veraPDF 1.30.4 in December 2026. Both comparisons run on every change.
[tools/veracheck](tools/veracheck/README.md) shows how to repeat them, and lists the known differences on
rare files. veraPDF remains the reference, and we still use it on the files we deliver.

## Questions and problems

Found a file where this and veraPDF disagree? Please [open an issue](https://github.com/legacyparity/pdfcheck/issues),
but **never attach a private document**. See [CONTRIBUTING](CONTRIBUTING.md).

The program is provided as is. We keep it in step with the checker on our site and promise no support;
for help with your own documents, [write to us](https://legacyparity.com/contact).

It was written with the help of AI (Claude) under our direction, and is judged by the comparisons above.

## Licence and credits

Copyright 2026 Gamma Quest, Inc. (Legacy Parity). [Mozilla Public License 2.0](LICENSE): use it anywhere,
also in commercial products; changes to these files must be shared under the same licence. These parts keep
their own:

- Rules: [veraPDF validation profiles](https://github.com/veraPDF/veraPDF-validation-profiles), veraPDF
  Consortium, [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/), unchanged. veraPDF does not endorse
  this program.
- Character tables: Adobe's CMap resources and Adobe Glyph List,
  [BSD 3-Clause](pdfcheck/cmapdata/LICENSE).
- Test files contain subsets of Liberation, DejaVu, Noto Sans CJK, TeX Gyre and Latin Modern under their
  own free licences.
