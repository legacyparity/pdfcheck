"""verdicts.py REPORT.xml OUT.json: the rules each file fails, from veraPDF's --format mrr report."""
import json, os, sys, xml.etree.ElementTree as E

out = {}
for job in E.parse(sys.argv[1]).iter("job"):
    report = job.find("validationReport")
    if report is None:
        continue
    out[os.path.basename(job.find("item/name").text)] = sorted(
        r.get("clause") + "-" + r.get("testNumber") for r in report.iter("rule") if r.get("status", "failed") == "failed")
json.dump(out, open(sys.argv[2], "w"), indent=0, sort_keys=True)
print(len(out), "files")
