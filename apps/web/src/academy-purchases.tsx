"use client";
import {useCallback,useEffect,useRef,useState} from "react";

import {bankOrderLabel,bankFiscalReceiptLabel,academyBankNoticeLabels,academyBankNoticeDeliveryLabel,requireBankHistory,type BankStatus,type BankHistory} from "../../../packages/contracts/src/academy-bank-purchase.ts";
export {bankOrderLabel,type BankStatus} from "../../../packages/contracts/src/academy-bank-purchase.ts";
export async function readBankHistory(cursor="",signal?:AbortSignal):Promise<BankHistory>{
 const response=await fetch("/v1/academy/bank/orders"+(cursor?`?cursor=${encodeURIComponent(cursor)}`:""),{cache:"no-store",credentials:"same-origin",signal:signal??AbortSignal.timeout(10000)});
 const data=await response.json();
 if(!response.ok)throw Object.assign(new Error(data.message_safe||"История покупок недоступна."),{status:response.status});
 return requireBankHistory(data);
}
export function AcademyPurchaseHistory({expectedIdentity,onOrders,onSessionLost}:{expectedIdentity?:string;onOrders?:(orders:readonly BankStatus[])=>void;onSessionLost?:()=>void}){
 const [history,setHistory]=useState<BankHistory|null>(null),[error,setError]=useState("");
 const [more,setMore]=useState(false);
 const epoch=useRef(0),account=useRef<string|null>(null),pages=useRef(1),loadingMore=useRef(false);
 const refresh=useCallback(async(clear=false)=>{
  const current=++epoch.current;
  if(clear){setHistory(null);onOrders?.([]);}
  try{
   const result=await readBankHistory();if(current!==epoch.current)return;
   // Re-read already displayed history pages rather than silently dropping
   // them after the next automatic update or retaining stale refund status.
   for(let index=1;index<pages.current&&result.next_cursor;index++){
    const following=await readBankHistory(result.next_cursor);if(current!==epoch.current)return;
    if(following.identity_id!==result.identity_id){setHistory(null);onOrders?.([]);onSessionLost?.();return;}
    result.orders.push(...following.orders.filter(row=>!result.orders.some(old=>old.order_id===row.order_id)));
    result.next_cursor=following.next_cursor;
   }
   if((expectedIdentity&&result.identity_id!==expectedIdentity)||(account.current&&account.current!==result.identity_id)){
    setHistory(null);onOrders?.([]);onSessionLost?.();account.current=null;return;
   }
   account.current=result.identity_id;setHistory(result);setError("");onOrders?.(result.orders);
  }catch(cause){if(current!==epoch.current)return;setHistory(null);onOrders?.([]);setError(cause instanceof Error?cause.message:"История покупок недоступна.");
   if([401,403].includes((cause as {status?:number})?.status??0)){account.current=null;onSessionLost?.();}
  }
 },[expectedIdentity,onOrders,onSessionLost]);
 useEffect(()=>{
  account.current=null;pages.current=1;void refresh(true);
  const onFocus=()=>{if(document.visibilityState==="visible")void refresh(true)};
  const onSession=()=>{epoch.current++;account.current=null;pages.current=1;setHistory(null);onOrders?.([]);void refresh(true)};
  window.addEventListener("apgic:client-session-established",onSession);window.addEventListener("focus",onFocus);document.addEventListener("visibilitychange",onFocus);
  const timer=setInterval(()=>{if(document.visibilityState==="visible"&&!loadingMore.current)void refresh()},5000);
  return ()=>{epoch.current++;clearInterval(timer);window.removeEventListener("apgic:client-session-established",onSession);window.removeEventListener("focus",onFocus);document.removeEventListener("visibilitychange",onFocus);};
 },[refresh]);
 const loadMore=async()=>{
  if(!history?.next_cursor||loadingMore.current)return;
  const current=++epoch.current,cursor=history.next_cursor,identity=history.identity_id;loadingMore.current=true;setMore(true);
  try{const result=await readBankHistory(cursor);if(current!==epoch.current)return;
   if(result.identity_id!==identity){setHistory(null);onOrders?.([]);onSessionLost?.();return;}
   pages.current++;setHistory(old=>old?.identity_id===identity?{...result,orders:[...old.orders,...result.orders.filter(row=>!old.orders.some(x=>x.order_id===row.order_id))]}:old);
  }catch(cause){if(current===epoch.current){setError(cause instanceof Error?cause.message:"История покупок недоступна.");if([401,403].includes((cause as {status?:number})?.status??0)){setHistory(null);onOrders?.([]);onSessionLost?.();}}}
  finally{loadingMore.current=false;setMore(false)};
 };
 return <section className="personal-section academy-purchase-history" aria-label="Мои покупки курсов"><h2>Мои покупки курсов</h2>
  {error?<p role="alert">{error}</p>:!history?<p role="status">Проверяем покупки на сервере…</p>:history.orders.length===0?<p>Покупок курсов пока нет.</p>:<ul>{history.orders.map(row=><li key={row.order_id}>
   <strong>{row.course_title}</strong><p>{(row.amount_minor/100).toLocaleString("ru-RU")} ₽ · {bankOrderLabel(row)}</p>
   {row.next_action==="OPEN_COURSE"||row.next_action==="CONTINUE_CHECKOUT"?<a href={`/academy?tab=catalog#course-${row.course_id}`}>{row.next_action==="OPEN_COURSE"?"Перейти к курсу":"Продолжить оплату"}</a>:null}
   {bankFiscalReceiptLabel(row)?<p>{bankFiscalReceiptLabel(row)}</p>:null}
   {row.notices&&<details><summary>Уведомления по покупке ({row.notices.length})</summary>
     {row.notices.length===0?<p>Записей уведомлений нет.</p>:<ul>{row.notices.map(n=><li key={n.id}><strong>{academyBankNoticeLabels[n.purpose]}</strong><p>{new Date(n.created_at).toLocaleString("ru-RU")}</p><p>{academyBankNoticeDeliveryLabel}</p></li>)}</ul>}
   </details>}
  </li>)}</ul>}
  {history?.next_cursor?<button type="button" disabled={more} onClick={()=>void loadMore()}>Предыдущие покупки</button>:null}
 </section>;
}
