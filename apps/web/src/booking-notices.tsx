"use client";
import {useCallback,useLayoutEffect,useRef,useState} from "react";
import {bookingNoticeHistoryDeliveryLines,bookingNoticeHistoryTitle,bookingNoticeHistorySubject,bookingNoticeHistoryRequest,parseBookingNoticeHistory,type BookingNoticeHistoryPage} from "../../../packages/contracts/src/booking-notices";
import {parseClientPersonalView} from "../../../packages/contracts/src/client-personal";

export function BookingNoticesView({expectedIdentity,role,onSessionLost}:{expectedIdentity?:string;role:"CLIENT"|"SPECIALIST";onSessionLost?:()=>void}){
 const [page,setPage]=useState<BookingNoticeHistoryPage|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const active=useRef<AbortController|null>(null),expiry=useRef<ReturnType<typeof setTimeout>|null>(null),opened=useRef(false),trail=useRef<string[]>([""]);
 const clear=useCallback(()=>{active.current?.abort();active.current=null;if(expiry.current!==null)clearTimeout(expiry.current);expiry.current=null;setPage(null);setBusy(false);},[]);
 const load=useCallback(async()=>{
  clear();if(!opened.current||document.visibilityState!=="visible")return;setError("");setBusy(true);
  const controller=new AbortController();active.current=controller;
  const timer=setTimeout(()=>controller.abort(),8000);
  const current=()=>opened.current&&active.current===controller&&!controller.signal.aborted&&document.visibilityState==="visible";
  try{
   const get=(path:string,init:RequestInit={})=>{const headers=new Headers(init.headers);headers.set("Accept","application/json");return fetch(path,{...init,credentials:"include",cache:"no-store",redirect:"error",signal:controller.signal,headers});};
   const read=async(path:string,init?:RequestInit)=>{const response=await get(path,init);if(response.status===401||response.status===403)throw new Error("SESSION");if(!response.ok)throw new Error("UNAVAILABLE");return response.json();};
   const owner=async(expected?:string)=>parseClientPersonalView(await read("/v1/client/personal",expected?{headers:{"X-Client-Personal-Identity":expected}}:undefined)).identity_id;
   const identity=await owner(expectedIdentity);if(expectedIdentity&&identity!==expectedIdentity)throw new Error("SESSION");
   // The specialist entry may initially discover the signed identity. Before
   // reading private history it must be confirmed by the same owner fence.
   if(!expectedIdentity&&await owner(identity)!==identity)throw new Error("SESSION");
   const after=trail.current.at(-1)??"",request=bookingNoticeHistoryRequest(role,identity,after);
   const result=parseBookingNoticeHistory(await read(request.path,request.init),identity,role,after);
   if(await owner(identity)!==identity)throw new Error("SESSION");
   if(!current())return;setPage(result);
   expiry.current=setTimeout(()=>{clear();if(opened.current&&document.visibilityState==="visible")void load();},5000);
  }catch(cause){if(active.current!==controller)return;if(cause instanceof Error&&cause.message==="SESSION"){opened.current=false;clear();onSessionLost?.();setError("Сессия изменилась. Войдите снова.");}else setError("Не удалось подтвердить историю уведомлений. Повторите проверку.");}
  finally{clearTimeout(timer);if(active.current===controller){active.current=null;setBusy(false);}}
 },[clear,expectedIdentity,onSessionLost,role]);
 // The optional history is not another session owner. As in native, only
 // an explicit user request opens its signed reads/polling. A new session
 // closes the panel, so a stale request cannot revoke an unrelated view.
 useLayoutEffect(()=>{
  opened.current=false;trail.current=[""];clear();setError("");
  const refresh=()=>{clear();setError("");if(opened.current&&document.visibilityState==="visible")void load();};
  const reset=()=>{opened.current=false;trail.current=[""];clear();setError("");};
  document.addEventListener("visibilitychange",refresh);window.addEventListener("focus",refresh);
  window.addEventListener("apgic:client-session-established",reset);window.addEventListener("pagehide",reset);
  return()=>{document.removeEventListener("visibilitychange",refresh);window.removeEventListener("focus",refresh);window.removeEventListener("apgic:client-session-established",reset);window.removeEventListener("pagehide",reset);opened.current=false;active.current?.abort();active.current=null;if(expiry.current!==null)clearTimeout(expiry.current);};
 },[clear,load]);
 const items=page?.items;
 return <section className="panel" aria-label="История уведомлений о записях"><h3>История уведомлений о записях</h3>
 <button type="button" disabled={busy} onClick={()=>{opened.current=true;trail.current=[""];void load();}}>{busy?"Проверяем…":"Обновить уведомления"}</button>
 {error&&<p role="alert">{error}</p>}
 {page&&<>{items?.length===0?<p>Нет уведомлений о записях в показанной истории.</p>:<ul>{items?.map(item=><li key={item.notice_id}><strong>{bookingNoticeHistoryTitle(item)}</strong> <time dateTime={item.created_at}>{new Date(item.created_at).toLocaleString("ru-RU")}</time><p>{bookingNoticeHistorySubject(item)}</p><ul>{bookingNoticeHistoryDeliveryLines(item).map(line=><li key={line}>{line}</li>)}</ul></li>)}</ul>}
 <p>Страница {trail.current.length}</p>
 <button type="button" disabled={busy||trail.current.length===1} onClick={()=>{trail.current.pop();void load();}}>Более новые уведомления</button>
 <button type="button" disabled={busy||!page.next_cursor} onClick={()=>{if(page.next_cursor){trail.current.push(page.next_cursor);void load();}}}>Более ранние уведомления</button></>}
 </section>;
}
