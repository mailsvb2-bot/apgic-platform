import {academyPreferencePath,academyLearningNoticePath,type AcademyNoticeRequest} from "../../../packages/contracts/src/academy-learning-notices.ts";
import type {PersonalSession} from "./client-personal-session.ts";
/** Signed personal transport for the exact existing preference owner and its
 * learning intent projection, never another recipient or external endpoint. */
export function nativeAcademyNoticeRequest(session:PersonalSession,current:()=>boolean,send:typeof fetch=fetch,signal?:AbortSignal):AcademyNoticeRequest{
 const origin=new URL(session.baseURL),local=origin.protocol==="http:"&&["localhost","127.0.0.1"].includes(origin.hostname);
 if((origin.protocol!=="https:"&&!local)||origin.username||origin.password||origin.search||origin.hash||origin.pathname!=="/")throw Error("ACADEMY_NOTICE_INVALID");
 return async(path,init)=>{
  const url=new URL(path,origin);if(!current()||signal?.aborted||url.origin!==origin.origin||![academyPreferencePath,academyLearningNoticePath,"/v1/client/personal"].includes(url.pathname)||init?.method!==undefined&&!["GET","POST"].includes(init.method)||init?.method==="POST"&&url.pathname!==academyPreferencePath)throw Error("ACADEMY_NOTICE_SESSION_CHANGED");
  const headers=new Headers(init?.headers);headers.set("Accept","application/json");if(session.sessionCookie)headers.set("Cookie",session.sessionCookie);
  const r=await send(url,{...init,headers,cache:"no-store",credentials:"include",redirect:"error",signal});if(!current()||signal?.aborted)throw Error("ACADEMY_NOTICE_SESSION_CHANGED");
  const value=r.ok?await r.json():null;if(!current()||signal?.aborted)throw Error("ACADEMY_NOTICE_SESSION_CHANGED");return {status:r.status,ok:r.ok,value};
 };
}
