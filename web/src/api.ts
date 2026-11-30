export type RecordData = Record<string, any>;
let token = sessionStorage.getItem('mvr-token') || '';
export function setToken(value: string){token=value; if(value)sessionStorage.setItem('mvr-token',value);else sessionStorage.removeItem('mvr-token');}
export function hasToken(){return !!token;}
export async function api(path:string,method='GET',body?:unknown):Promise<any>{
 const response=await fetch('/api/v1'+path,{method,headers:{Authorization:`Bearer ${token}`,'Content-Type':'application/json'},body:body===undefined?undefined:JSON.stringify(body)});
 const data=response.status===204?null:await response.json();if(!response.ok)throw new Error(data?.error?.message||`HTTP ${response.status}`);return data;
}
export async function upload(file:File,onProgress:(done:number,total:number,id:string)=>void){
 const key=`mvr-upload:${file.name}:${file.size}:${file.lastModified}`;let id=sessionStorage.getItem(key);
 if(!id){id=(await api('/uploads','POST',{size_bytes:file.size})).id as string;sessionStorage.setItem(key,id);}
 let state=await api(`/uploads/${id}`);let offset=state.offset;
 while(offset<file.size){const chunk=await file.slice(offset,offset+(8<<20)).arrayBuffer();const hash=Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',chunk))).map(v=>v.toString(16).padStart(2,'0')).join('');const response=await fetch(`/api/v1/uploads/${id}`,{method:'PATCH',headers:{Authorization:`Bearer ${token}`,'Upload-Offset':String(offset),'X-Chunk-SHA256':hash},body:chunk});const result=await response.json();if(!response.ok)throw new Error(result?.error?.message||'Upload failed');offset=result.offset;onProgress(offset,file.size,id);}
 const result=await api(`/uploads/${id}/publish`,'POST');sessionStorage.removeItem(key);return result;
}
export async function download(path:string,name:string){const r=await fetch('/api/v1'+path,{headers:{Authorization:`Bearer ${token}`}});if(!r.ok)throw new Error(`Download HTTP ${r.status}`);const picker=(window as any).showSaveFilePicker;if(picker){const handle=await picker({suggestedName:name});const stream=await handle.createWritable();await r.body!.pipeTo(stream);}else{await r.body?.cancel();throw new Error('Use the CLI pull command for a streamed download in this browser.');}}
