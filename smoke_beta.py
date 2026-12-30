#!/usr/bin/env python3
"""Real API1 subprocess with synthetic disabled legacy profile; no external traffic."""
import base64,json,pathlib,subprocess,sys,tempfile,time,struct
binary=pathlib.Path(sys.argv[1]).resolve();test='vless://c6f1540c-e385-45b0-878a-083d82ca09c6@proxy.example.org:443?security=reality&sni=front.example.org&fp=firefox&pbk='+base64.urlsafe_b64encode(bytes([1])*32).decode().rstrip('=')+'&type=grpc&serviceName=test&support-x25519mlkem768=true'
def req(p,m,params=None):
 b=json.dumps({'method':m,'params':params or {}}).encode();p.stdin.write(struct.pack('<I',len(b))+b);p.stdin.flush();h=p.stdout.read(4);assert len(h)==4;size=struct.unpack('<I',h)[0];assert size<10000;return json.loads(p.stdout.read(size))['result']
def action(p,a,step='',value=''):return req(p,'panel.action',{'action':a,'step':step,'value':value})
def done(p):
 b=b'{"method":"shutdown"}';p.stdin.write(struct.pack('<I',len(b))+b);p.stdin.flush();assert p.wait(4)==0;assert p.stderr.read()==b'';assert not p.stdout.read()
def launch(d):
 p=subprocess.Popen([binary],cwd=d,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE);assert req(p,'init',{'api':1})['api']==1;return p
with tempfile.TemporaryDirectory() as d:
 legacy=pathlib.Path(d,'profile.json');old={'vless':test,'password':'a'*32,'enabled':False};legacy.write_text(json.dumps(old));p=launch(d)
 print(next(x for x in pathlib.Path(f'/proc/{p.pid}/status').read_text().splitlines() if x.startswith('VmRSS:')))
 assert action(p,'import')['prompt']['type']=='password';assert 'слот' in action(p,'hwid')['prompt']['label'];assert action(p,'hwid','consent','no')['message']=='Отменено';assert not pathlib.Path(d,'device-identity.json').exists();assert 'https' not in str(action(p,'list')).lower();g=action(p,'list')['prompt']['options'][0]['value'];opts=action(p,'list','group',g)['prompt']['options'];assert len(opts)==1;assert 'vless://' not in str(opts);assert action(p,'ping-nodes')['prompt']['step']=='group';res=action(p,'ping-services')['message'];assert ('Нет подтверждённого' in res or 'Нет локальной IPv4' in res);assert 'API' not in action(p,'cancel-check')['message'];assert 'a'*32 in action(p,'connect')['message'];action(p,'stop');done(p)
 p=launch(d);assert 'a'*32 in action(p,'connect')['message'];action(p,'erase','confirm','УДАЛИТЬ');done(p);assert json.loads(legacy.read_text())==old;assert json.loads(pathlib.Path(d,'pool.json').read_text())['groups'] is None
 p=launch(d);assert 'Сначала' in action(p,'connect')['message'];done(p)
 print('PASS: framed API1, legacy password migration, source and node selector, explicit HWID consent denial, persistent stop, clear tombstone, rollback source unchanged, stdout/stderr clean')
