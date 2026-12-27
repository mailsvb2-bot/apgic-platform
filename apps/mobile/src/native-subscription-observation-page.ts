import {storeObservationPath,requireStoreObservationPage} from "../../../packages/contracts/src/store-subscription-observation-page.ts";
import {readPersonalBookingScope,readPersonalSessionJSON,type PersonalSession} from "./client-personal-session.ts";
export async function readNativeSubscriptionObservationPage(session:PersonalSession,identity:string,id:string,after:string,current:()=>boolean,send:typeof fetch=fetch){
 const path=storeObservationPath(id,after);
 const owner=async()=>{const p=await readPersonalBookingScope(session,current,send);if(!current()||p.identity_id!==identity)throw Error("SUBSCRIPTION_SESSION_CHANGED");};
 await owner();const c=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  const result=await Promise.race([readPersonalSessionJSON(session,path,{headers:{"X-Subscription-Identity":identity},signal:c.signal},current,send),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{c.abort();reject(Error("SUBSCRIPTION_HISTORY_UNAVAILABLE"));},5000);})]);
  if(result.status===401||result.status===403)throw Error("SUBSCRIPTION_SESSION_CHANGED");
  if(!result.ok)throw Error("SUBSCRIPTION_HISTORY_UNAVAILABLE");
  const page=requireStoreObservationPage(result.value,identity,id,after);await owner();return page;
 }finally{if(timer!==undefined)clearTimeout(timer);}
}
