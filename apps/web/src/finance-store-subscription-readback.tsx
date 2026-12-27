"use client";
import {useEffect,useRef,useState} from "react";
import type {FinanceStoreSubscriptionReadback as Readback} from "../../../packages/contracts/src/generated/apgic-v1";
import {validSubscriptionID,requireStoreSubscriptionOperatorReadback} from "../../../packages/contracts/src/store-subscription-operator-readback";
import {subscriptionStateLabels} from "../../../packages/contracts/src/store-subscription-history";
import {formatFinanceMinor} from "../../../packages/contracts/src/finance-money";
import {loadClientPersonal} from "./client-personal-api";
const evidence:Record<string,string>={SIGNED_NONFINANCIAL_OBSERVATION:"Последнее изменение доступа подтверждено подписанным наблюдением",LEGACY_LOCAL_RECORD:"Историческая локальная запись; новое списание или продление не подтверждены",NO_PROJECTION:"Последующее событие подписки не зафиксировано",REVIEW_REQUIRED:"Проекция требует сверки"};
export default function FinanceStoreSubscriptionReadback({onStepUpRequired}:{onStepUpRequired:()=>void}){
 const [id,setId]=useState(""),[result,setResult]=useState<Readback|null>(null),[busy,setBusy]=useState(false),[message,setMessage]=useState("");
 const active=useRef<AbortController|null>(null),expiry=useRef<ReturnType<typeof setTimeout>|null>(null);
 function invalidate(){active.current?.abort();active.current=null;if(expiry.current!==null)clearTimeout(expiry.current);expiry.current=null;setResult(null);setBusy(false);}
 useEffect(()=>{
  const hash=()=>{invalidate();setMessage("");const value=window.location.hash.slice(1);const target=value.startsWith("store-subscription=")?value.slice(19):"";if(validSubscriptionID(target))setId(target);};
  const reset=()=>{invalidate();setMessage("Для просмотра повторите проверку.");};
  hash();window.addEventListener("hashchange",hash);window.addEventListener("apgic:client-session-established",reset);window.addEventListener("focus",reset);window.addEventListener("pagehide",reset);document.addEventListener("visibilitychange",reset);
  return()=>{window.removeEventListener("hashchange",hash);window.removeEventListener("apgic:client-session-established",reset);window.removeEventListener("focus",reset);window.removeEventListener("pagehide",reset);document.removeEventListener("visibilitychange",reset);active.current?.abort();active.current=null;if(expiry.current!==null)clearTimeout(expiry.current);};
 },[]);
 async function read(){
  const target=id.trim().toLowerCase();if(!validSubscriptionID(target)||active.current)return;
  invalidate();setBusy(true);setMessage("");const c=new AbortController();active.current=c;const current=()=>active.current===c&&!c.signal.aborted;
  const timer=setTimeout(()=>{if(current()){invalidate();setMessage("Проверка не завершилась вовремя.");}},8000);
  try{
   const before=await loadClientPersonal("",c.signal);if(!current())return;
   const res=await fetch("/v1/finance/operations/store-subscriptions/"+target,{credentials:"include",cache:"no-store",headers:{"X-Finance-Identity":before.identity_id},signal:c.signal});if(!current())return;
   if(res.status===428){onStepUpRequired();setMessage("Подтвердите личность в общем блоке MFA и повторите проверку.");return;}
   if(res.status===401||res.status===403){setMessage("Доступ к диагностике больше не подтверждён.");return;}
   if(res.status===404){setMessage("Подписка не найдена.");return;}
   if(!res.ok)throw Error();
   const value=await res.json();if(!current())return;
   const after=await loadClientPersonal("",c.signal);if(!current())return;
   if(document.visibilityState!=="visible"||after.identity_id!==before.identity_id)throw Error();
   setResult(requireStoreSubscriptionOperatorReadback(value,target,before.identity_id));expiry.current=setTimeout(()=>{setResult(null);setMessage("Снимок устарел. Повторите проверку.");},30_000);
  }catch{if(current())setMessage("Не удалось подтвердить диагностику подписки.");}
  finally{clearTimeout(timer);if(current()){active.current=null;setBusy(false);}}
 }
 return <section aria-label="Диагностика подписки магазина">
 <h2>Проверить подписку магазина</h2><p>Проверка сохранённой исходной покупки и истории доступа по ID подписки. Не выполняет продление, возврат или запрос к магазину.</p>
 <label htmlFor="finance-store-subscription">ID подписки</label><input id="finance-store-subscription" value={id} onChange={e=>{invalidate();setMessage("");setId(e.target.value);}} autoComplete="off"/>
 <button type="button" disabled={busy||!validSubscriptionID(id.trim())} onClick={()=>void read()}>{busy?"Проверяем…":"Проверить диагностику подписки"}</button>
 {message&&<p role="status">{message}</p>}
 {result&&<dl>
 <dt>Подписка</dt><dd>{result.entitlement_id}</dd><dt>Исходный заказ</dt><dd>{result.original_order_id}</dd><dt>Магазин</dt><dd>{result.store_method==="APPLE_IAP"?"App Store":"Google Play"}</dd>
 <dt>Исходная покупка</dt><dd>{result.original_capture_proof==="SIGNED_ORIGINAL_CAPTURE"?"Исходное списание подтверждено сохранёнными доказательствами":"Исходное списание не подтверждено"}</dd>
 {result.original_captured_minor!==undefined&&<><dt>Подтверждённая сумма исходной покупки</dt><dd>{formatFinanceMinor(result.original_captured_minor,result.original_currency!)}</dd></>}
 <dt>Текущее состояние доступа</dt><dd>{subscriptionStateLabels[result.effective_access_state]}</dd>
 {result.subject_restricted&&<><dt>Ограничения субъекта</dt><dd>Действуют ограничения аккаунта или подтверждённое удаление.</dd></>}
 <dt>Доказательство последнего события</dt><dd>{evidence[result.latest_evidence]}</dd>
 {result.latest_event_type&&<><dt>Последнее сохранённое событие</dt><dd>{result.latest_event_type} · {new Date(result.latest_event_at!).toLocaleString("ru-RU")}</dd><dt>Последовательность события доступа</dt><dd>{result.last_domain_sequence}</dd></>}
 <dt>Последняя принятая последовательность доставки</dt><dd>{result.last_transport_sequence}</dd><dt>Следующая ожидаемая последовательность доставки</dt><dd>{result.next_expected_transport_sequence}</dd>
 <dt>Подписанные применённые наблюдения</dt><dd>{result.signed_applied_observations}</dd><dt>Подписанные устаревшие наблюдения без изменения доступа</dt><dd>{result.signed_stale_observations}</dd>
 <dt>Сохранённые отложенные квитанции</dt><dd>{result.deferred_receipts}</dd>
 <dd>Отвергнутые разрывы последовательности не сохраняются как квитанции; отсутствие отложенных записей не доказывает полноту событий магазина.</dd>
 <dt>Продление и окончание периода</dt><dd>Подтверждение продления не подключено; срок окончания неизвестен.</dd>
 <dt>Снимок APGIC</dt><dd>{new Date(result.observed_at).toLocaleString("ru-RU")}</dd>
 </dl>}</section>;
}
