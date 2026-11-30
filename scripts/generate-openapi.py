#!/usr/bin/env python3
"""Generate a versioned route inventory plus schemas from the implemented API."""
import json,re
from pathlib import Path
base=Path(__file__).resolve().parents[1]
routes=[]
for source in (base/'internal/api').glob('*.go'):
 if not source.name.endswith('_test.go'):
  routes += re.findall(r's\.mux\.HandleFunc\("(GET|POST|PUT|PATCH|DELETE) ([^"\n]+)"',source.read_text())
# Two original handlers dispatch nested paths for the initial API.
routes=[(m,p) for m,p in routes if p not in ('/api/v1/artifacts/','/api/v1/objects/')]
routes += [('GET','/api/v1/artifacts/{namespace}/{name}/{version}'),('DELETE','/api/v1/artifacts/{namespace}/{name}/{version}'),('GET','/api/v1/objects/{digest}'),('GET','/api/v1/openapi.json'),('GET','/api/v1/capabilities.json')]
schemas={
 ('POST','/api/v1/login'):{'username':'string','password':'string','namespace':'string'},
 ('POST','/api/v1/users'):{'username':'string','password':'string','role':'string'},
 ('POST','/api/v1/tokens'):{'subject':'string','role':'string','expires_in_hours':'integer'},
 ('POST','/api/v1/organizations'):{'id':'string','name':'string'},
 ('POST','/api/v1/namespaces'):{'name':'string','organization':'string','quota_bytes':'integer'},
 ('POST','/api/v1/publishers'):{'publisher':'string','public_key':'string'},
 ('POST','/api/v1/uploads'):{'size_bytes':'integer'},
 ('POST','/api/v1/transfers'):{'artifact':'string','host_id':'string','priority':'integer'},
 ('POST','/api/v1/replication'):{'artifact':'string','target':'string'},
 ('POST','/api/v1/compatibility/check'):{'artifact':'string','host_id':'string','host':'object'},
 ('PUT','/api/v1/settings'):{'quota_bytes':'integer','require_signatures':'boolean'},
 ('PUT','/api/v1/retention'):{'keep_versions':'integer','min_age_hours':'integer','enabled':'boolean'},
 ('POST','/api/v1/gc'):{'dry_run':'boolean','min_age_seconds':'integer'},
 ('POST','/api/v1/retention/run'):{'dry_run':'boolean'},
 ('POST','/api/v1/hosts'):{'id':'string','name':'string','profile':'object','simulated':'boolean'},
 ('POST','/api/v1/hosts/{id}/heartbeat'):{'profile':'object','cache':'object','agent_version':'string'},
 ('PATCH','/api/v1/transfers/{id}'):{'status':'string','bytes_done':'integer','error':'string','lease_id':'string'},
}
paths={}
for method,path in sorted(set(routes)):
 op={'operationId':method.lower()+'_'+re.sub('[^a-z0-9]+','_',path.lower()).strip('_'),'summary':method+' '+path,'responses':{'200':{'description':'Successful JSON response'},'400':{'description':'Invalid request'},'401':{'description':'Missing, expired or revoked credential'},'403':{'description':'Insufficient role or scope'},'404':{'description':'Not found in credential namespace'},'409':{'description':'Immutable conflict, offset or lease conflict'},'422':{'description':'Validation or trust policy rejection'},'429':{'description':'Rate or concurrency limit'}}}
 parameters=[{'name':n,'in':'path','required':True,'schema':{'type':'string'}} for n in re.findall(r'{([^}]+)}',path)]
 if method=='GET' and '{' not in path and path.startswith('/api/v1/'):
  parameters += [{'name':n,'in':'query','schema':{'type':'integer','minimum':v,'default':d}} for n,v,d in [('limit',1,50),('offset',0,0)] ]
 if parameters:op['parameters']=parameters
 if path in ('/health','/ready','/api/v1/login'):op['security']=[]
 if method=='POST':op['responses']['201']={'description':'Created'}
 if method in ('DELETE','PUT','PATCH'):op['responses']['204']={'description':'Completed without response body'}
 if (method,path) in schemas:
  op['requestBody']={'required':True,'content':{'application/json':{'schema':{'type':'object','properties':{k:{'type':v} for k,v in schemas[(method,path)].items()},'additionalProperties':False}}}}
 if method=='POST' and path.endswith('/provenance'):
  op['requestBody']={'required':True,'content':{'application/json':{'schema':{'$ref':'#/components/schemas/DSSEEnvelope'}}}}
 if path.endswith('/publish') and path=='/api/v1/artifacts/publish' or method=='PATCH' and path=='/api/v1/uploads/{id}':
  op['requestBody']={'required':True,'content':{'application/octet-stream':{'schema':{'type':'string','format':'binary'}}}}
 if path=='/api/v1/uploads/{id}' and method=='PATCH':
  op.setdefault('parameters',[]).extend([{'name':name,'in':'header','required':True,'schema':{'type':'string'}} for name in ['Upload-Offset','X-Chunk-SHA256']])
 if path=='/api/v1/objects/{digest}':op.setdefault('parameters',[]).append({'name':'Range','in':'header','schema':{'type':'string'}});op['responses']['206']={'description':'Partial object content'}
 paths.setdefault(path,{})[method.lower()]=op
spec={'openapi':'3.1.0','info':{'title':'MicroVM Artifact Registry','version':'0.1.0','description':'All tenant operations use the namespace in the bearer credential. See API.md for policies and streaming details.'},'security':[{'bearer':[]}],'paths':paths,'components':{'securitySchemes':{'bearer':{'type':'http','scheme':'bearer'}},'schemas':{'Manifest':json.loads((base/'spec/manifest-v1.schema.json').read_text()),'DSSEEnvelope':{'type':'object','required':['payloadType','payload','signatures'],'properties':{'payloadType':{'type':'string'},'payload':{'type':'string','contentEncoding':'base64'},'signatures':{'type':'array','items':{'type':'object','required':['keyid','sig'],'properties':{'keyid':{'type':'string'},'sig':{'type':'string'}}}}}}}}}
raw=json.dumps(spec,indent=2)+'\n'
(base/'docs/api/openapi.json').write_text(raw);(base/'internal/api/openapi.json').write_text(raw)
print(f'Generated {len(routes)} operations across {len(paths)} paths')
