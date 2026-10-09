"""Read-only inventory from a pinned Git tree. Never connects to a server."""
import argparse,hashlib,json,re,subprocess
from pathlib import Path

def git(*args):
 return subprocess.check_output(['git',*args])
def inventory(commit):
 files=git('ls-tree','-r','--name-only',commit).decode().splitlines()
 selected=[f for f in files if (f.startswith('frontend/src/') and f.endswith(('.tsx','.ts','.css')) and '.test.' not in f) or f.startswith('internal/api/') and f.endswith('.go') and '_test' not in f or f == 'internal/web/login_template.go' or (f.startswith(('internal/web/', 'internal/server/', 'internal/taskcenter/', 'internal/notification/')) and f.endswith('.go') and '_test' not in f)]
 result={'commit':git('rev-parse',commit).decode().strip(),'method':'git show pinned tree; regex inventory is discovery evidence, not functional or visual validation','files':[]}
 for f in selected:
  raw=git('show',commit+':'+f);source=raw.decode('utf-8');matches=[]
  for n,line in enumerate(source.splitlines(),1):
   if re.search(r'(Button|button|onClick|onSubmit|MenuItem|contextMenu|Route|/api/v8|/ws/v8|v8Api\.|disabled=|aria-|poll|retry|cancel|AbortController|Loading|loading|empty|error)',line,re.I):
    matches.append({'line':n,'text':line[:1000]})
  result['files'].append({'path':f,'sha256':hashlib.sha256(raw).hexdigest(),'lines':len(source.splitlines()),'matches':matches})
 return result

def main():
 parser=argparse.ArgumentParser();parser.add_argument('--commit',required=True);parser.add_argument('--output',type=Path,required=True);args=parser.parse_args()
 result=inventory(args.commit);args.output.parent.mkdir(parents=True,exist_ok=True);args.output.write_text(json.dumps(result,ensure_ascii=False,indent=2),encoding='utf-8')
 print('Pinned source inventory:',result['commit'],'files:',len(result['files']))
if __name__=='__main__':main()
