"use client";
import {useCallback,useLayoutEffect,useRef,useState} from "react";
import {bookingNoticeDeliveryLines,bookingNoticeLabels,bookingNoticePath,parseBookingNotices} from "../../../packages/contracts/src/booking-notices";
import type {BookingNoticePage} from "../../../packages/contracts/src/generated/apgic-v1";
import {parseClientPersonalView} from "../../../packages/contracts/src/client-personal";

export function BookingNoticesView({expectedIdentity,role,onSessionLost}:{expectedIdentity?:string;role:"CLIENT"|"SPECIALIST";onSessionLost?:()=>void}){
 const [page,setPage]=useState<BookingNoticePage|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const active=useRef<AbortController|null>(null),expiry=useRef<ReturnType<typeof setTimeout>|null>(null),opened=useRef(false);
 const clear=useCallback(()=>{active.current?.abort();active.current=null;if(expiry.current!==null)clearTimeout(expiry.current);expiry.current=null;setPage(null);setBusy(false);},[]);
 const load=useCallback(async()=>{
  clear();if(!opened.current||document.visibilityState!=="visible")return;setError("");setBusy(true);
  const controller=new AbortController();active.current=controller;
  const timer=setTimeout(()=>controller.abort(),8000);
  const current=()=>opened.current&&active.current===controller&&!controller.signal.aborted&&document.visibilityState==="visible";
  try{
   const get=(path:string,identity?:string)=>fetch(path,{credentials:"include",cache:"no-store",signal:controller.signal,headers:{Accept:"application/json",...(identity?{"X-Booking-Notice-Identity":identity}:{})}});
   const read=async(path:string,identity?:string)=>{const response=await get(path,identity);if(response.status===401||response.status===403)throw new Error("SESSION");if(!response.ok)throw new Error("UNAVAILABLE");return response.json();};
   const owner=async()=>parseClientPersonalView(await read("/v1/client/personal")).identity_id;
   const identity=await owner();if(expectedIdentity&&identity!==expectedIdentity)throw new Error("SESSION");
   const result=parseBookingNotices(await read(bookingNoticePath,identity),identity);
   if(await owner()!==identity)throw new Error("SESSION");
   if(!current())return;setPage(result);
   expiry.current=setTimeout(()=>{clear();if(opened.current&&document.visibilityState==="visible")void load();},5000);
  }catch(cause){if(active.current!==controller)return;if(cause instanceof Error&&cause.message==="SESSION"){opened.current=false;clear();onSessionLost?.();setError("Сессия изменилась. Войдите снова.");}else setError("Не удалось подтвердить историю уведомлений. Повторите проверку.");}
  finally{clearTimeout(timer);if(active.current===controller){active.current=null;setBusy(false);}}
 },[clear,expectedIdentity,onSessionLost]);
 // The optional history is not another session owner. As in native, only
 // an explicit user request opens its signed reads/polling. A new session
 // closes the panel, so a stale request cannot revoke an unrelated view.
 useLayoutEffect(()=>{
  opened.current=false;clear();setError("");
  const refresh=()=>{clear();setError("");if(opened.current&&document.visibilityState==="visible")void load();};
  const reset=()=>{opened.current=false;clear();setError("");};
  document.addEventListener("visibilitychange",refresh);window.addEventListener("focus",refresh);
  window.addEventListener("apgic:client-session-established",reset);window.addEventListener("pagehide",reset);
  return()=>{document.removeEventListener("visibilitychange",refresh);window.removeEventListener("focus",refresh);window.removeEventListener("apgic:client-session-established",reset);window.removeEventListener("pagehide",reset);opened.current=false;active.current?.abort();active.current=null;if(expiry.current!==null)clearTimeout(expiry.current);};
 },[clear,load]);
 const items=page?.items.filter(item=>item.recipient_role===role);
 return <section className="panel" aria-label="История уведомлений о записях"><h3>История уведомлений о записях</h3>
 <button type="button" disabled={busy} onClick={()=>{opened.current=true;void load();}}>{busy?"Проверяем…":"Обновить уведомления"}</button>
 {error&&<p role="alert">{error}</p>}
 {page&&<>{page.truncated&&<p>Показаны только последние 50 уведомлений вашей учётной записи.</p>}
 {items?.length===0?<p>Нет уведомлений о записях в показанной истории.</p>:<ul>{items?.map(item=><li key={item.notice_id}><strong>{bookingNoticeLabels[item.purpose]}</strong> <time dateTime={item.created_at}>{new Date(item.created_at).toLocaleString("ru-RU")}</time><p>Запись {item.booking_id}</p><ul>{bookingNoticeDeliveryLines(item).map(line=><li key={line}>{line}</li>)}</ul></li>)}</ul>}</>}
 </section>;
}
