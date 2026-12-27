"use client";
import {useEffect,useRef,useState} from "react";
import type {SpecialistFinanceHistory} from "../../../../packages/contracts/src/generated/apgic-v1";
import {requireSpecialistFinanceHistory,specialistFinanceHistoryPath,specialistFinancePageSize,specialistFinanceHistoryLines} from "../../../../packages/contracts/src/specialist-finance-history";
import {SpecialistFinanceReportView} from "./finance-report";
import {parseClientPersonalView} from "../../../../packages/contracts/src/client-personal";

export function SpecialistFinanceHistoryView(){
  const [page,setPage]=useState<SpecialistFinanceHistory|null>(null);
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState("");
  const path=useRef<string[]>([""]);
  const active=useRef<AbortController|null>(null);
  const expire=useRef<ReturnType<typeof setTimeout>|null>(null);
  const clear=()=>{
    active.current?.abort();active.current=null;
    if(expire.current!==null){clearTimeout(expire.current);expire.current=null;}
    setPage(null);setBusy(false);
  };
  async function load(){
    clear();setError("");setBusy(true);
    const controller=new AbortController();active.current=controller;
    const timeout=setTimeout(()=>controller.abort(),8000);
    try{
      const cursor=path.current.at(-1)??"";
      const request=(url:string,expected?:string)=>fetch(url,{credentials:"include",cache:"no-store",redirect:"error",headers:{Accept:"application/json",...(expected?{"X-Finance-Identity":expected}:{})},signal:controller.signal});
      const owner=async()=>{
        const scope=await request("/v1/client/personal");
        if(scope.status===401||scope.status===403)throw new Error("Сессия не подтверждена. Войдите снова.");
        if(!scope.ok)throw new Error("Не удалось подтвердить текущую учётную запись.");
        return parseClientPersonalView(await scope.json()).identity_id;
      };
      const identity=await owner();
      const response=await request(specialistFinanceHistoryPath(cursor),identity);
      if(response.status===401||response.status===403)throw new Error("Сессия не подтверждена. Войдите снова.");
      if(response.status===404){path.current=[""];throw new Error("Страница больше недоступна. Обновите историю.");}
      if(!response.ok)throw new Error("Не удалось получить историю расчётов.");
      const result=requireSpecialistFinanceHistory(await response.json(),specialistFinancePageSize,identity);
      if(await owner()!==identity)throw new Error("Учётная запись изменилась. Обновите историю.");
      if(active.current!==controller||controller.signal.aborted||document.visibilityState!=="visible")return;
      setPage(result);
      expire.current=setTimeout(()=>{clear();if(document.visibilityState==="visible")void load();},5000);
    }catch(cause){
      if(active.current===controller)setError(controller.signal.aborted?"Сервер не ответил вовремя. Повторите проверку.":cause instanceof Error&&cause.message!=="FINANCE_HISTORY_INVALID"?cause.message:"Сервер вернул непроверенные сведения.");
    }finally{
      clearTimeout(timeout);
      if(active.current===controller){active.current=null;setBusy(false);}
    }
  }
  useEffect(()=>{
    void load();
    const visibility=()=>{
      if(document.visibilityState!=="visible"){clear();setError("");}
      else {path.current=[""];void load();}
    };
    const revoke=()=>{clear();path.current=[""];setError("");};
    window.addEventListener("apgic:client-session-established",revoke);
    window.addEventListener("pagehide",revoke);
    document.addEventListener("visibilitychange",visibility);
    return ()=>{
      document.removeEventListener("visibilitychange",visibility);
      window.removeEventListener("apgic:client-session-established",revoke);
      window.removeEventListener("pagehide",revoke);
      active.current?.abort();active.current=null;
      if(expire.current!==null)clearTimeout(expire.current);
    };
  // Each mount or visibility return obtains a new server read.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  },[]);
  const time=(value:string)=>new Date(value).toLocaleString("ru-RU");
  return <section className="panel" aria-label="История расчётов по консультациям">
    <h3>История расчётов по консультациям</h3>
    <p>Платёжный провайдер принимает и распределяет деньги. Здесь отражены ваши консультационные заказы, а не внутренний кошелёк. Курсы и другие услуги в этот раздел пока не входят.</p>
    <SpecialistFinanceReportView/>
    <button type="button" disabled={busy} onClick={()=>{path.current=[""];void load();}}>{busy?"Проверяем…":"Обновить историю"}</button>
    {error&&<p role="alert">{error}</p>}
    {page&&<>
      <p role="status">Сведения APGIC на {time(page.observed_at)}.</p>
      {page.items.length===0?<p>Нет консультационных заказов на этой странице.</p>:<ul className="finance-history-list">
        {page.items.map(item=>{
          const s=item.status;
          return <li key={s.order_id} className="journey-stage">
            <h4>Заказ {s.order_id}</h4>
            <dl>
              {specialistFinanceHistoryLines(item,time).map(([label,value])=><div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
            </dl>
          </li>;
        })}
      </ul>}
      <nav aria-label="Страницы истории расчётов">
        <button type="button" disabled={path.current.length<2||busy} onClick={()=>{path.current.pop();void load();}}>Предыдущая</button>
        <button type="button" disabled={!page.next_cursor||busy} onClick={()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load();}}}>Следующая</button>
      </nav>
    </>}
  </section>;
}
