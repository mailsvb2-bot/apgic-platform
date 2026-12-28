import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import type {RescheduleSession} from "./booking-reschedule-client.ts";
import {SPECIALIST_SCHEDULE_IDENTITY_HEADER as OWNER_HEADER,parseSchedulePolicy,parseCalendarWorkspace,validCalendarUUID} from "../../../packages/contracts/src/specialist-calendar.ts";
const schedulePath=/^\/v1\/specialist\/(?:workspace|schedule-policy(?:\/confirmed-owner)?|offers(?:\/[0-9a-f-]+\/slots(?:\/confirmed-owner)?)?|slots\/[0-9a-f-]+(?:\/change-unused)?)$/i;
export async function nativeScheduleRequest(session:RescheduleSession,path:string,identity:string,current:()=>boolean,init:RequestInit={},send:typeof fetch=fetch){
 const base=new URL(session.baseURL);
 if(base.origin!==canonicalAPGICOrigin&&!/^http:\/\/127\.0\.0\.1(?::\d+)?$/.test(base.origin))throw Error("Недопустимый адрес календаря.");
 const url=new URL(path,base.origin);
 if(url.origin!==base.origin||!schedulePath.test(url.pathname)||!validCalendarUUID(identity)||!current())throw Error("Сессия специалиста изменилась.");
 const headers=new Headers(init.headers);headers.set("Accept","application/json");headers.set(url.pathname==="/v1/specialist/workspace"?"X-Specialist-Workspace-Identity":OWNER_HEADER,identity);
 if(session.sessionCookie)headers.set("Cookie",session.sessionCookie);
 const controller=new AbortController(),abort=()=>controller.abort();let timer:ReturnType<typeof setTimeout>|undefined;
 if(init.signal?.aborted)abort();else init.signal?.addEventListener("abort",abort,{once:true});
 try{
  const res=await Promise.race([send(url.toString(),{...init,headers,credentials:"include",cache:"no-store",redirect:"error",signal:controller.signal}),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(Error("Сервер не ответил вовремя. Повторите проверку."));},8000);})]);
  if(!current()||res.status===401||res.status===403)throw Error("Сессия специалиста изменилась.");
  return res;
 }finally{if(timer!==undefined)clearTimeout(timer);init.signal?.removeEventListener("abort",abort);}
}
export async function nativeScheduleJSON(res:Response,current:()=>boolean):Promise<unknown>{
 let timer:ReturnType<typeof setTimeout>|undefined;
 try{const value=await Promise.race([res.json(),new Promise<never>((_,reject)=>{timer=setTimeout(()=>reject(Error("Сервер не ответил вовремя. Повторите проверку.")),8000);})]);if(!current())throw Error("Сессия специалиста изменилась.");return value;}
 finally{if(timer!==undefined)clearTimeout(timer);}
}

export async function nativeReadSchedulePolicy(session:RescheduleSession,identity:string,current:()=>boolean,send:typeof fetch=fetch){
 const res=await nativeScheduleRequest(session,"/v1/specialist/schedule-policy",identity,current,{},send);
 const view=res.ok?parseSchedulePolicy(await nativeScheduleJSON(res,current),identity):null;
 if(!current()||!view)throw Error("Не удалось подтвердить часовую зону и владельца расписания.");
 return view.policy;
}
export async function nativeReadCalendarEntries(session:RescheduleSession,identity:string,current:()=>boolean,range:{from:string;until:string}){
 const res=await nativeScheduleRequest(session,"/v1/specialist/workspace?"+new URLSearchParams(range),identity,current);
 const view=res.ok?parseCalendarWorkspace(await nativeScheduleJSON(res,current),range,identity):null;
 if(!current()||!view)throw Error("Не удалось подтвердить владельца расписания.");
 return view.entries;
}
