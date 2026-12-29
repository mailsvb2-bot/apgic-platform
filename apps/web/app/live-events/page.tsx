"use client";
import { useEffect, useRef, useState } from "react";
import {liveEventCatalogPath,readLiveEventCatalogPage} from "../../../../packages/contracts/src/live-event-catalog";
import Link from "next/link";

import type {LiveEvent} from "../../../../packages/contracts/src/r9-live-events";
const formatNames: Record<string,string>={ WEBINAR:"Вебинар",GROUP:"Групповая встреча",WORKSHOP:"Мастер-класс",QA:"Вопросы и ответы",CONFERENCE:"Конференция" };
export default function LiveEventsPage(){
 const [items,setItems]=useState<LiveEvent[]>([]);
 const [loading,setLoading]=useState(true);
 const [error,setError]=useState("");
 const [next,setNext]=useState<string|undefined>();
 const generation=useRef(0);const request=useRef<AbortController|null>(null);
 async function load(after?:string){
  if(after&&request.current)return;
  request.current?.abort();const controller=new AbortController();request.current=controller;
  const epoch=++generation.current;setLoading(true);setError("");
  if(!after){setItems([]);setNext(undefined)}
  try{
   const r=await fetch(liveEventCatalogPath(after),{cache:"no-store",credentials:"include",signal:controller.signal});
   if(!r.ok)throw new Error(r.status===409?"Список изменился. Обновите мероприятия.":r.status===404?"Раздел пока не подключён.":"Мероприятия сейчас недоступны.");
   const data=readLiveEventCatalogPage(await r.json(),after?items:[]);
   if(generation.current!==epoch)return;
   setItems(after?[...items,...data.events]:data.events);setNext(data.next_cursor);
  }catch(e){if(generation.current===epoch){setError(e instanceof Error?e.message:"Не удалось загрузить список.");if(after){setNext(undefined);setItems([])}}}
  finally{if(generation.current===epoch){request.current=null;setLoading(false)}}
 }
 useEffect(()=>{void load();return()=>{generation.current++;request.current?.abort();request.current=null}},[]);
 return <main className="site-shell">
  <header className="site-header"><Link className="brand" href="/"><span className="brand-mark">A</span> APGIC</Link><nav className="top-nav" aria-label="Разделы"><Link href="/">Главная</Link><Link href="/organization/live-events">Организатору</Link></nav></header>
  <section className="live-events-panel">
   <p className="section-kicker">Прямые эфиры и группы</p>
   <h1>Встречи, вебинары и мастер-классы</h1>
   <p>Регистрация проходит в APGIC. Подключение к эфиру будет доступно только после подтверждения готовности видеосервиса.</p>
   {loading&&<p role="status">Загружаем мероприятия…</p>}
   {error&&<p role="alert">{error}</p>}
   {!loading&&!error&&items.length===0&&<p>Сейчас нет опубликованных мероприятий.</p>}
   <ul className="live-events-grid">{items.map(e=><li key={e.id} className="live-event-card">
    <p className="section-kicker">{formatNames[e.format]||e.format}</p>
    <h2><Link href={`/live-events/${encodeURIComponent(e.id)}`}>{e.title}</Link></h2>
    <p>{e.description}</p>
    <p><strong>Начало:</strong> {new Date(e.starts_at).toLocaleString("ru-RU")}</p>
    <p><strong>Мест:</strong> {e.registered} из {e.capacity}</p>
    <p><strong>Участие:</strong> {e.price_minor===0?"Бесплатно":`${new Intl.NumberFormat("ru-RU",{style:"currency",currency:"RUB"}).format(e.price_minor/100)} · ${e.commercial_status==="RESERVATION_ONLY"?"только временный резерв, без оплаты":"оплата недоступна"}`}</p>
    <Link className="button-link primary-action" href={`/live-events/${encodeURIComponent(e.id)}`}>Подробнее</Link>
   </li>)}</ul>
   {next&&!error&&<button disabled={loading} onClick={()=>void load(next)}>Показать ещё</button>}
   <button disabled={loading} onClick={()=>void load()}>Обновить мероприятия</button>
  </section>
 </main>
}
