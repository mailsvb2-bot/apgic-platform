import {academyLearningHistoryPage} from "../../../packages/contracts/src/academy-learning-history.ts";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import {readPersonalBookingScope,type PersonalSession} from "./client-personal-session.ts";
// Native opens only the application-owned download page, never a private
// export payload, a session token, or an external recipient. Browser signs in
// independently and downloads the same complete owner-scoped snapshot.
export async function openNativeAcademyHistoryExport(session:PersonalSession,current:()=>boolean,open:(url:string)=>Promise<unknown>,send:typeof fetch=fetch):Promise<boolean>{
 if(!current())return false;
 const origin=new URL(session.baseURL),local=origin.protocol==="http:"&&["localhost","127.0.0.1"].includes(origin.hostname);
 if((origin.protocol!=="https:"&&!local)||origin.username||origin.password||origin.search||origin.hash||origin.pathname!=="/")throw Error("ACADEMY_HISTORY_EXPORT_INVALID");
 const signedFetch:typeof fetch=(url,init)=>send(url,{...init,redirect:"error"});
 const first=await readPersonalBookingScope(session,current,signedFetch);
 if(!current())return false;
 const second=await readPersonalBookingScope(session,current,signedFetch);
 if(!current()||first.identity_id!==second.identity_id)throw Error("ACADEMY_HISTORY_EXPORT_SESSION_CHANGED");
 await open(canonicalAPGICOrigin+academyLearningHistoryPage);return true;
}
