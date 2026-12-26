import {parseClientPersonalView} from "../../../packages/contracts/src/client-personal.ts";
import {requestVerifiedFreeLiveEntry,type FreeLiveEntryScope} from "../../../packages/contracts/src/free-live-entry.ts";
import {validLiveSeatID} from "../../../packages/contracts/src/live-event-seat.ts";
import type {LiveRegistration} from "../../../packages/contracts/src/r9-live-events.ts";

// The current signed API session and exact registration are re-read before
// AND after one explicit provider request, not trusted from the catalog cache.
export async function openWebFreeLiveEvent(scope:FreeLiveEntryScope,current:()=>boolean,open:(url:string)=>void,send:typeof fetch=fetch,timeoutMS=8000):Promise<boolean>{
 const controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 const active=()=>current()&&!controller.signal.aborted;
 const read=async(path:string,method:"GET"|"POST",owner=false):Promise<unknown>=>{
  if(!active())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
  const response=await send(path,{method,credentials:"include",cache:"no-store",redirect:"error",signal:controller.signal,headers:{Accept:"application/json",...(owner?{"X-Live-Identity":scope.identity}:{})}});
  if(!active()||response.status===401||response.status===403)throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
  if(!response.ok)throw new Error("LIVE_FREE_ENTRY_UNAVAILABLE");
  return response.json();
 };
 try {
  if(!validLiveSeatID(scope.eventID)||!validLiveSeatID(scope.identity)||!validLiveSeatID(scope.registrationID))throw new Error("LIVE_FREE_ENTRY_INVALID");
  const path="/v1/live-events/"+scope.eventID;
  const signedOwner=async()=>{const owner=parseClientPersonalView(await read("/v1/client/personal","GET"));if(owner.identity_id!==scope.identity||!active())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");};
  const readRegistration=async()=>{await signedOwner();const reg=await read(path+"/registration","GET",true) as LiveRegistration;await signedOwner();return reg;};
  const grant=await Promise.race([requestVerifiedFreeLiveEntry(scope,active,readRegistration,()=>read(path+"/join","POST",true)),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("LIVE_FREE_ENTRY_TIMEOUT"));},timeoutMS);})]);
  if(!active()||Date.parse(grant.expires_at)<=Date.now())return false;
  open(grant.join_url);return true;
 }finally{if(timer!==undefined)clearTimeout(timer);controller.abort();}
}
