"""Offline integrity gate for this audit. No production connection or business test."""
import argparse,csv,hashlib,json,re,subprocess
from collections import Counter
from pathlib import Path

STATES={'已实现且实测通过','已实现但未验证','部分实现','实测失败','依赖受阻','尚未实现','不适用'}
COLUMNS={'编号','模块','子功能','入口','运行版本','实现状态','功能状态','验证状态','UI/反馈问题','证据','优先级','建议','验收标准','用户目标','前置条件','允许角色','支持连接方式','操作步骤','实际结果','任务或数据变化'}
def validate_rows(rows):
 errors=[]
 if not rows:return ['Matrix must contain features']
 if COLUMNS-set(rows[0]):errors.append('Required columns missing')
 ids=[r.get('编号') for r in rows]
 if len(set(ids))!=len(ids):errors.append('Duplicate feature identifiers')
 for r in rows:
  ident=r.get('编号','?')
  if r.get('功能状态') not in STATES:errors.append(ident+': unknown state')
  for col in COLUMNS:
   if not str(r.get(col,'')).strip():errors.append(ident+': empty '+col)
  if r.get('功能状态')=='已实现且实测通过' and '历史' not in r.get('验证状态','') and not ('生产' in r.get('验证状态','') and re.search(r'[0-9a-f]{7,40}',r.get('验证状态','')) and 'production-' in r.get('证据','')):
   errors.append(ident+': missing versioned real-pass provenance')
 return errors

def validate(root):
 evidence=root/'acceptance-results/product-maturity-audit-2026-10-09'
 report=root/'docs/archive/product-maturity-audit-2026-10-09.md'
 with (root/'docs/archive/product-maturity-matrix-2026-10-09.csv').open(encoding='utf-8-sig',newline='') as f:rows=list(csv.DictReader(f))
 errors=validate_rows(rows);summary=json.loads((evidence/'matrix-summary.json').read_text(encoding='utf-8'))
 if summary['subfeatures']!=len(rows) or summary['modules']!=len(set(r['模块'] for r in rows)):errors.append('Summary does not match matrix')
 if summary['statuses']!=dict(Counter(r['功能状态'] for r in rows)):errors.append('State totals differ')
 identity=json.loads((evidence/'production-identity.json').read_text(encoding='utf-8'))
 if identity['actualBinaryHash']!=identity['manifestBinaryHash']:errors.append('Binary identity differs')
 if identity['frontendHash']!=identity['frontendManifestHash']:errors.append('Frontend identity differs')
 inventory=json.loads((evidence/'source-inventory.json').read_text(encoding='utf-8'))
 if inventory['commit']!=identity['commit']:errors.append('Source is not pinned to production identity')
 tree=set(subprocess.check_output(['git','ls-tree','-r','--name-only',identity['commit']],cwd=root).decode().splitlines())
 for entry in inventory['files']:
  if entry['path'] not in tree:errors.append('Unknown pinned file '+entry['path'])
 for match in re.finditer(r'\]\(([^)]+)\)',report.read_text(encoding='utf-8')):
  target=match.group(1).split('#')[0]
  if '://' not in target and not (report.parent/target).resolve().exists():errors.append('Missing report link '+target)
 images=json.loads((evidence/'screenshot-provenance.json').read_text(encoding='utf-8'))
 for img in images['files']:
  if hashlib.sha256((evidence/img['file']).read_bytes()).hexdigest()!=img['sha256']:errors.append('Image hash changed '+img['file'])
 scanned=[]
 # Look for likely secret values, not identifiers such as password/token fields in pinned code.
 patterns={'provider key':r'sk-[a-zA-Z0-9]{20,}', 'private key':r'-----BEGIN (?:RSA |OPENSSH |EC )?PRIVATE KEY-----', 'auth value':r'Bearer\s+[A-Za-z0-9_-]{24,}', 'credential value':r'(?i)(?:password|secret|api_key)\s*[=:]\s*[\x22\x27][A-Za-z0-9_-]{16,}[\x22\x27]'}
 for p in [report,root/'docs/archive/product-maturity-matrix-2026-10-09.csv',*evidence.iterdir()]:
  if not p.is_file() or p.suffix=='.png':continue
  s=p.read_text(encoding='utf-8-sig');scanned.append(str(p.relative_to(root)))
  for rule,pattern in patterns.items():
   if re.search(pattern,s):errors.append('Possible secret in '+str(p.relative_to(root))+' ('+rule+')')
 return {'scope':'offline audit artifact integrity only; no production business or visual test', 'passed':not errors,'errors':errors,'modules':len(set(r['模块'] for r in rows)),'subfeatures':len(rows),'pinnedCommit':identity['commit'],'textFilesScanned':len(scanned),'checks':['required fields/states/unique IDs','summary consistency','binary/frontend recorded identity consistency','pinned source provenance','report file references','historical screenshot hashes','likely secret value patterns'],'notExecuted':['production business operations','current production visuals','Go/React runtime gates (not executed by this artifact validator)']}

def main():
 parser=argparse.ArgumentParser();parser.add_argument('--root',type=Path,default=Path.cwd());parser.add_argument('--output',type=Path);args=parser.parse_args()
 result=validate(args.root.resolve());payload=json.dumps(result,ensure_ascii=False,indent=2)
 if args.output:args.output.write_text(payload,encoding='utf-8')
 print(payload)
 raise SystemExit(0 if result['passed'] else 1)
if __name__=='__main__':main()
