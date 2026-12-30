import {readPersonalBookingScope,type PersonalSession} from "./client-personal-session.ts";
import {liveSeatPath,requireLiveSeatReadback,validLiveSeatID,liveSeatCanCancel,liveSeatCanReserve,changeLiveSeat,type LiveSeatReadback} from "../../../packages/contracts/src/live-event-seat.ts";
export const liveSeatRefreshMS=5000;
type Mutation={kind:"RESERVE";basis:LiveSeatReadback;key:string}|{kind:"CANCEL";basis:LiveSeatReadback};
const keyPattern=/^[A-Za-z0-9._~-]{16,128}$/;
let sequence=0;
export function nativeLiveSeatKey(eventID:string){if(!validLiveSeatID(eventID))throw new Error("LIVE_SEAT_INVALID");return "native-seat-"+eventID+"-"+Date.now().toString(36)+"-"+(++sequence).toString(36);}
export async function readNativeLiveSeat(session:PersonalSession,eventID:string,current:()=>boolean,mutation?:Mutation,send:typeof fetch=fetch,timeoutMS=8000):Promise<LiveSeatReadback&{mutationConfirmed?:boolean}>{
 const path=liveSeatPath(eventID),base=new URL(session.baseURL);
 const local=base.protocol==="http:"&&["localhost","127.0.0.1"].includes(base.hostname);
 if((base.protocol!=="https:"&&!local)||base.username||base.password||base.search||base.hash||base.pathname!=="/")throw new Error("LIVE_SEAT_INVALID");
 const owner=async()=>{
  if(!current())throw new Error("LIVE_SEAT_SESSION_CHANGED");
  const scope=await readPersonalBookingScope(session,current,send,timeoutMS);
  if(!current()||!validLiveSeatID(scope.identity_id))throw new Error("LIVE_SEAT_SESSION_CHANGED");
  return scope.identity_id;
 };
 const identity=await owner();
 if(mutation&&(mutation.basis.identity_id!==identity||mutation.basis.event_id!==eventID))throw new Error("LIVE_SEAT_SESSION_CHANGED");
 const controller=new AbortController();
 const live=()=>current()&&!controller.signal.aborted;
 let timer:ReturnType<typeof setTimeout>|undefined;
 const request=async(method:"GET"|"POST"|"DELETE",extra:Record<string,string>={})=>{
  if(!current())throw new Error("LIVE_SEAT_SESSION_CHANGED");
  const headers=new Headers({Accept:"application/json","X-Live-Identity":identity,...extra});
  if(session.sessionCookie)headers.set("Cookie",session.sessionCookie);
  const response=await send(new URL(path,base).toString(),{method,headers,credentials:"include",cache:"no-store",redirect:"error",signal:controller.signal});
  if(!current())throw new Error("LIVE_SEAT_SESSION_CHANGED");
  if(response.status===401||response.status===403)throw new Error("LIVE_SEAT_SESSION_CHANGED");
  if(!response.ok)throw Object.assign(new Error("LIVE_SEAT_UNAVAILABLE"),{status:response.status});
  return method==="GET"?requireLiveSeatReadback(await response.json(),eventID,identity):method==="POST"?await response.json():null;
 };
 try{
  return await Promise.race([
   (async()=>{
    const read=async()=>{
     const result=await request("GET");
     if(!result||await owner()!==identity||!current())throw new Error("LIVE_SEAT_SESSION_CHANGED");
     return result as LiveSeatReadback;
    };
    if(!mutation)return await read();
    if(mutation.kind==="RESERVE"&&(!keyPattern.test(mutation.key)||!liveSeatCanReserve(mutation.basis.hold)))throw new Error("LIVE_SEAT_INVALID");
    if(mutation.kind==="CANCEL"&&(!mutation.basis.hold||!liveSeatCanCancel(mutation.basis.hold)))throw new Error("LIVE_SEAT_INVALID");
    const outcome=await changeLiveSeat(mutation.basis,mutation.kind,live,read,async()=>mutation.kind==="RESERVE"
     ?request("POST",{"Idempotency-Key":mutation.key})
     :request("DELETE",{"X-Live-Hold":mutation.basis.hold!.id}));
    return {...outcome.readback,mutationConfirmed:outcome.confirmed};
   })(),
   new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("LIVE_SEAT_TIMEOUT"));},timeoutMS);}),
  ]);
 }finally{if(timer!==undefined)clearTimeout(timer);}
}
