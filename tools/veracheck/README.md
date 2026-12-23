# Comparing pdfcheck with veraPDF

`pdfcheck/verdicts_test.go` compares every PDF/UA-1 rule with what veraPDF 1.30.4 said:

- on 220 invented files (`pdfcheck/testdata/invented.zip`), always;
- on veraPDF's own PDF/UA-1 test files, when `PDFCHECK_CORPUS` names a copy of
  https://github.com/veraPDF/veraPDF-corpus (CC BY 4.0; the workflow fetches it). They are not
  copied here.

To look for new differences, make a fresh set (any seed), let veraPDF judge it, and compare:

```sh
python3 tools/veracheck/gen.py /tmp/new 70000 500 table      # or form, xform, note, media
python3 tools/veracheck/genfont.py /tmp/new 70000 500
java -Xmx3g -jar cli-1.30.4.jar --flavour ua1 --format mrr -r /tmp/new > /tmp/new.xml
python3 tools/veracheck/verdicts.py /tmp/new.xml /tmp/new.json
PDFCHECK_SET=/tmp/new PDFCHECK_VERDICTS=/tmp/new.json go test ./pdfcheck -run TestFreshSet -v
```

veraPDF's Java source is not read for this work: the rules come from its published profile, and
behaviour the rules leave open is learned by giving both programs the same file.

Known differences: strings of random bytes in Chinese, Japanese and Korean fonts, hexadecimal
strings with characters that are not hexadecimal digits, and the width of Latin codes in an EUC-H
font whose compact program has no character numbers.
