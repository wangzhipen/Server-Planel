"""Explicit production host lifecycle check; uses formal credentials and APIs.
No default network execution. Only owned host/user/credential records are mutated.
Existing target is used for a single harmless Tunnel terminal command.
"""
import argparse, importlib.util, json, pathlib, secrets, time, datetime, re, hashlib
import websocket

def run(a):
 if not a.execute: raise RuntimeError('explicit execution required')
 spec=importlib.util.spec_from_file_location('private_auth',a.auth_helper);auth=importlib.util.module_from_spec(spec);spec.loader.exec_module(auth)
 assert a.base==auth.BASE and a.host_id==auth.HOST
 evidence={'environment':'PRODUCTION_REAL_API_WS','time':datetime.datetime.now(datetime.timezone.utc).isoformat(),'expectedPanelCommit':a.commit,'checks':[],'cleanup':{},'visual':'NOT_VERIFIED; browser binding timeout'}
 evidence['testScriptSha256']=hashlib.sha256(pathlib.Path(__file__).read_bytes()).hexdigest()
 session=None;uid=None;owned_hosts=[];owned_users=[];credential=None;member_sessions=[];ws=None
 def record(name,**data):evidence['checks'].append({'name':name,'result':'PASS_REAL',**data})
 def denied(s,method,path,body=None):
  response=s.request(method,a.base+path,json=body,timeout=20);assert response.status_code==403,(path,response.status_code);return response.status_code
 try:
  session,uid=auth.session();runtime=auth.api(session,'GET','/api/v8/runtime');evidence['runtime']=runtime
  assert runtime.get('commit')==a.commit and runtime.get('schemaVersion')==27
  manifest=json.loads(a.manifest.read_text(encoding='utf-8'))
  assert manifest['commit']==a.commit and manifest['version']==runtime['version']
  for actual,expected in [('apiContractHash','contractHash'),('frontendHash','frontendHash'),('featureManifestHash','featureManifestHash')]:assert runtime[actual]==manifest[expected]
  served=session.get(a.base+'/static/react/frontend-manifest.json',timeout=20);assert served.status_code==200 and served.json()['frontendHash']==manifest['frontendHash']
  record('authenticated runtime identity and formal administrator account')
  nonce=secrets.token_hex(5);credential=auth.api(session,'POST','/api/v8/credentials',json={'username':'closure-'+nonce,'password':secrets.token_urlsafe(32)})['credential']['id']
  existing=auth.api(session,'GET','/api/v8/hosts')['hosts'];addresses={h['address'] for h in existing};candidates=[f'192.0.2.{i}' for i in range(241,255) if f'192.0.2.{i}' not in addresses];assert len(candidates)>=2
  payloads={}
  for index,state in enumerate([None,False]):
   payload={'name':'closure-host-'+nonce+'-'+str(index),'address':candidates[index],'connectionMode':'direct','credentialId':credential,'sshPort':22,'rdpPort':3389}
   if state is not None:payload['enabled']=state
   host=auth.api(session,'POST','/api/v8/hosts',json=payload)['host'];owned_hosts.append(host['id']);payloads[host['id']]=payload
   stored=auth.api(session,'GET','/api/v8/hosts/'+host['id'])['host'];assert stored['enabled']==(state is None);assert 'credentialId' not in stored
   record('default enabled create' if state is None else 'explicit disabled create and metadata readback',hostId=host['id'],enabled=stored['enabled'])
  target=owned_hosts[1];payload=payloads[target];payload.pop('enabled');payload['name']+='-edited'
  edited=auth.api(session,'PATCH','/api/v8/hosts/'+target,json=payload)['host'];assert edited['enabled'] is False
  listed=auth.api(session,'GET','/api/v8/hosts')['hosts'];assert any(h['id']==target and h['enabled'] is False for h in listed)
  record('omitted edit retains disabled; administrator list/detail can manage',hostId=target)
  for mode in ['assigned','unassigned']:
   password=secrets.token_urlsafe(32);username='closure_'+mode+'_'+nonce
   user=auth.api(session,'POST','/api/v8/users',json={'username':username,'password':password,'role':'member'})['user'];owned_users.append(user['id'])
   if mode=='assigned':auth.api(session,'POST','/api/v8/users/'+user['id']+'/hosts',json={'hostId':target})
   member=auth.login(username,password);member_sessions.append(member)
   assert not any(c['id']==credential for c in auth.api(member,'GET','/api/v8/credentials')['credentials'])
   denied(member,'GET','/api/v8/hosts/'+target);denied(member,'PATCH','/api/v8/hosts/'+target,{**payload,'enabled':True})
   assert not any(h['id']==target for h in auth.api(member,'GET','/api/v8/hosts')['hosts'])
  for role,s in [('admin',session),('assigned',member_sessions[0]),('unassigned',member_sessions[1])]:
   statuses={}
   for suffix in ['/workspace','/capabilities','/files/download?path=/tmp/closure-fixture','/docker','/monitor/current']:
    statuses[suffix]=denied(s,'GET','/api/v8/hosts/'+target+suffix)
   headers={'Origin':a.base,'Cookie':'; '.join(c.name+'='+c.value for c in s.cookies)}
   try:
    channel=websocket.create_connection(a.base.replace('http://','ws://')+'/ws/v8/terminal?hostId='+target,header=['Cookie: '+headers['Cookie']],origin=a.base,timeout=10);channel.close();raise AssertionError('disabled WS admitted')
   except websocket.WebSocketBadStatusException as error:assert error.status_code==403
   record('disabled business/WS denial '+role,hostId=target,statuses=statuses)
  restored=auth.api(session,'PATCH','/api/v8/hosts/'+target,json={**payload,'enabled':True})['host'];assert restored['enabled'] is True
  assert auth.api(member_sessions[0],'GET','/api/v8/hosts/'+target)['host']['id']==target
  assert any(h['id']==target for h in auth.api(member_sessions[0],'GET','/api/v8/hosts')['hosts'])
  denied(member_sessions[1],'GET','/api/v8/hosts/'+target)
  auth.api(session,'DELETE','/api/v8/users/'+owned_users[0]+'/hosts/'+target)
  denied(member_sessions[0],'GET','/api/v8/hosts/'+target)
  assert not any(h['id']==target for h in auth.api(member_sessions[0],'GET','/api/v8/hosts')['hosts'])
  record('re-enable restores only assigned access; grant revocation denies existing session new requests',hostId=target)
  changed=auth.api(session,'PATCH','/api/v8/hosts/'+target,json={**payload,'name':'closure-final-'+nonce})['host'];assert changed['enabled'] is True
  record('omitted edit retains enabled state',hostId=target)
  auth.api(session,'POST','/api/v8/users/'+owned_users[0]+'/hosts',json={'hostId':target})
  assert auth.api(member_sessions[0],'GET','/api/v8/hosts/'+target)['host']['enabled'] is True
  stopped=auth.api(session,'PATCH','/api/v8/hosts/'+target,json={**payload,'enabled':False})['host'];assert stopped['enabled'] is False
  assert auth.api(session,'GET','/api/v8/hosts/'+target)['host']['enabled'] is False
  denied(member_sessions[0],'GET','/api/v8/hosts/'+target);denied(session,'GET','/api/v8/hosts/'+target+'/workspace')
  assert auth.api(session,'PATCH','/api/v8/hosts/'+target,json={**payload,'enabled':True})['host']['enabled'] is True
  assert auth.api(member_sessions[0],'GET','/api/v8/hosts/'+target)['host']['enabled'] is True
  record('enabled to disabled then restored; cached member session obeys current state',hostId=target)
  evidence['ownedResources']={'hosts':owned_hosts,'users':owned_users,'credential':credential}
  # Existing web01 is never disabled, edited, re-enrolled or granted to temporary members.
  cookie='; '.join(c.name+'='+c.value for c in session.cookies)
  ws=websocket.create_connection(a.base.replace('http://','ws://')+'/ws/v8/terminal?hostId='+a.host_id,header=['Cookie: '+cookie],origin=a.base,timeout=20)
  opened=json.loads(ws.recv());assert opened.get('type')=='opened' and opened.get('sessionId'),'terminal opening acknowledgement missing'
  marker='CLOSURE_'+nonce.upper();ws.send(json.dumps({'type':'input','data':f"printf '\\n{marker}:%s\\n' \"$(hostname)\"\n"}))
  output='';deadline=time.monotonic()+20;host_match=None
  while time.monotonic()<deadline:
   ws.settimeout(max(.1,deadline-time.monotonic()))
   frame=json.loads(ws.recv());assert frame.get('type')!='error','terminal rejected command';text=frame.get('data',frame.get('payload',''));output+=text if isinstance(text,str) else ''
   host_match=re.search(r'(?:\r?\n)'+marker+r':([^\r\n]+)\r?\n',output)
   if host_match:break
  assert host_match and host_match.group(1)=='web01-64.125'
  connection=auth.api(session,'GET','/api/v8/hosts/'+a.host_id+'/workspace')['connection'];assert connection.get('activeSessions',0)>=1 and connection.get('sessionScope')=='current-user' and connection.get('mode')=='agent' and connection.get('tunnelStatus')=='AUTHENTICATED'
  record('minimal existing Agent Tunnel actual terminal identity',hostId=a.host_id,sessionId=opened['sessionId'],transport='Agent Tunnel',transportEvidence='agent mode plus authenticated current-user/host observer during this actual session',hostname=host_match.group(1),connection=connection)
  ws.close();ws=None;evidence['result']='PASS_REAL_SCOPED_CASES'
 except Exception as error:
  evidence['result']='FAIL_REAL';evidence['failure']=str(error);raise
 finally:
  if ws:ws.close()
  if session:
   for member in member_sessions:
    try:member.post(a.base+'/logout',timeout=10);member.close()
    except Exception:pass
   for user in owned_users:
    try:auth.api(session,'DELETE','/api/v8/users/'+user)
    except Exception:evidence['cleanup'].setdefault('remainingUsers',[]).append(user)
   for host in owned_hosts:
    try:auth.api(session,'DELETE','/api/v8/hosts/'+host,json={'confirm':True})
    except Exception:evidence['cleanup'].setdefault('remainingHosts',[]).append(host)
   if credential:
    try:auth.api(session,'DELETE','/api/v8/credentials/'+credential)
    except Exception:evidence['cleanup']['remainingCredential']=credential
   try:
    remaining=auth.api(session,'GET','/api/v8/hosts')['hosts'];assert not any(h['id'] in owned_hosts for h in remaining)
    assert not any(c['id']==credential for c in auth.api(session,'GET','/api/v8/credentials')['credentials'])
    assert not any(u['id'] in owned_users for u in auth.api(session,'GET','/api/v8/users')['users'])
    evidence['cleanup']['ownedRecordsAbsent']=True
    for attempt in range(6):
     conn=auth.api(session,'GET','/api/v8/hosts/'+a.host_id+'/workspace')['connection']
     if conn.get('activeSessions')==0:break
     time.sleep(1)
    evidence['cleanup']['activeSessionsZero']=conn.get('activeSessions')==0
    auth.api(session,'PUT','/api/v8/users/'+uid,json={'role':'admin','status':'disabled'});session.post(a.base+'/logout',timeout=10)
    evidence['cleanup']['accountDisabled']=True;evidence['cleanup']['sessionRevoked']=session.get(a.base+'/api/v8/runtime',timeout=10,allow_redirects=False).status_code in [401,403]
   except Exception:evidence['cleanup']['accountDisabled']=False
   session.close()
  if any(k.startswith('remaining') for k in evidence['cleanup']) or not all(evidence['cleanup'].get(k) for k in ['activeSessionsZero','accountDisabled','sessionRevoked']):evidence['result']='FAIL_CLEANUP'
  a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_text(json.dumps(evidence,ensure_ascii=False,indent=2),encoding='utf-8')
 return 0 if evidence['result']=='PASS_REAL_SCOPED_CASES' else 1

if __name__=='__main__':
 parser=argparse.ArgumentParser();parser.add_argument('--execute',action='store_true')
 for field in ['base','host-id','commit']:parser.add_argument('--'+field,required=True)
 for field in ['auth-helper','output','manifest']:parser.add_argument('--'+field,required=True,type=pathlib.Path)
 raise SystemExit(run(parser.parse_args()))
