"use client";

import { FormEvent, useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import {requireLiveEntryGrant} from "../../../../../packages/contracts/src/free-live-entry";
import {firstOrganizerPosition,organizerPagePath,requireOrganizerPage,freeOrganizerTarget,uncertainOrganizerTransition,requireFreeOrganizerTransition,readFreeOrganizerTransition,requireOrganizerAttendance,organizerAttendanceLines,requireOrganizerAttendanceSync,requireOrganizerCreatedDraft,type OrganizerPosition} from "../../../../../packages/contracts/src/live-organizer-page";
import type {LiveOrganizerDraftInput,LiveOrganizerEvent} from "../../../../../packages/contracts/src/generated/apgic-v1";
import type {LiveAttendanceSummary} from "../../../../../packages/contracts/src/r9-live-events";

type MediaGrant={join_url:string;expires_at:string;role:string};
type OrganizerScope={identity:string;organization:string;generation:number};
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
function ownerPath(organization:string){return `/v1/organizations/${encodeURIComponent(organization)}/live-events/owner-v1`;}
function eventAction(id:string,action:string){return `/v1/live-events/${encodeURIComponent(id)}/${action}/owner-v1`;}
function ownerHeaders(scope:OrganizerScope){return {"X-Live-Identity":scope.identity,"X-Live-Organization":scope.organization};}
function validateGrant(grant:MediaGrant){try{requireLiveEntryGrant(grant,"host");return true;}catch{return false;}}
type LifecycleAttempt={scope:OrganizerScope;event:LiveEvent;target:string};
type PageAttempt={scope:OrganizerScope;target:OrganizerPosition};
type CreateAttempt={scope:OrganizerScope;input:LiveOrganizerDraftInput;body:string;key:string;eventID?:string};
type Organization = { id: string; name: string };
type Product = { id: string; name: string; status: string };
type EventState = "DRAFT" | "PUBLISHED" | "LIVE" | "COMPLETED" | "CANCELLED";
type LiveEvent = {
  id: string;
  organization_id: string;
  title: string;
  state: EventState;
  starts_at: string;
  ends_at: string;
  capacity: number;
  registered: number;
  recording_available: boolean;
  price_minor: number;
  product_id?: string;
  commercial_status?: "PAYMENT_NOT_CONFIGURED"|"FREE_REGISTRATION"|"RESERVATION_ONLY";
  paid_reservations_enabled?: boolean;
  reservation_release_available?: boolean;
  paid_cancel_available?:boolean;
  organizer_refund_requested?:number;
  organizer_refund_unconfirmed?:number;
  organizer_refund_confirmed?:number;
  reserved?: number;
};
const transitions: Partial<Record<EventState, { action: string; label: string }>> = {
  DRAFT: { action: "publish", label: "Опубликовать" },
  PUBLISHED: { action: "start", label: "Начать эфир" },
  LIVE: { action: "complete", label: "Завершить" },
};
async function request<T>(url: string, init: RequestInit = {}): Promise<T> {
  const result = await fetch(url, { cache: "no-store", credentials: "include", ...init });
  const payload = await result.json().catch(error => { if(result.ok&&init.signal?.aborted)throw error;return {}; });
  if (!result.ok) throw Object.assign(new Error(payload?.message_safe || payload?.error?.message || `Ошибка ${result.status}`),{status:result.status});
  return payload as T;
}
export default function ManageLiveEvents() {
  const [organizations, setOrganizations] = useState<Organization[]>([]);
  const [org, setOrg] = useState("");
  const [items, setItems] = useState<LiveEvent[]>([]);
  const [attendance, setAttendance] = useState<Record<string, LiveAttendanceSummary>>({});
  const [mediaPrepared, setMediaPrepared] = useState<Record<string, boolean>>({});
  const [hostGrants, setHostGrants] = useState<Record<string, MediaGrant>>({});
  const [participants, setParticipants] = useState<Record<string, string[]>>({});
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [format, setFormat] = useState<LiveOrganizerDraftInput["format"]>("WEBINAR");
  const [start, setStart] = useState("");
  const [duration, setDuration] = useState(60);
  const [capacity, setCapacity] = useState(25);
  const [paid, setPaid] = useState(false);
  const [product, setProduct] = useState("");
  const [price, setPrice] = useState("");
  const [products, setProducts] = useState<Product[]>([]);
  const [productOrg, setProductOrg] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);

  const [scope,setScope]=useState<OrganizerScope|null>(null);
  const positionRef=useRef<OrganizerPosition>(firstOrganizerPosition()),readEpoch=useRef(0);
  const [position,setPosition]=useState<OrganizerPosition>(firstOrganizerPosition),[nextCursor,setNextCursor]=useState("");
  const scopeRef=useRef<OrganizerScope|null>(null),generation=useRef(0),activeOrg=useRef(""),working=useRef(false);
  const pendingLifecycle=useRef<LifecycleAttempt|null>(null);
  const [unconfirmedLifecycle,setUnconfirmedLifecycle]=useState<LifecycleAttempt|null>(null);
  const pendingCreate=useRef<CreateAttempt|null>(null);
  const [unconfirmedCreate,setUnconfirmedCreate]=useState(false);
  const pendingPage=useRef<PageAttempt|null>(null);
  const [unconfirmedPage,setUnconfirmedPage]=useState<PageAttempt|null>(null);
  const clearPrivate=useCallback(()=>{
    generation.current++;readEpoch.current++;scopeRef.current=null;working.current=false;pendingCreate.current=null;setUnconfirmedCreate(false);pendingLifecycle.current=null;setUnconfirmedLifecycle(null);pendingPage.current=null;setUnconfirmedPage(null);positionRef.current=firstOrganizerPosition();setPosition(positionRef.current);setNextCursor("");
    setScope(null);setBusy(false);setItems([]);setAttendance({});setMediaPrepared({});setHostGrants({});setParticipants({});setProducts([]);setProduct("");setProductOrg("");setNotice("");setError("");
    setTitle("");setDescription("");setStart("");setDuration(60);setCapacity(25);setPaid(false);setPrice("");
  },[]);
  const selectOrg=useCallback((value:string)=>{
    if(activeOrg.current===value)return;
    clearPrivate();activeOrg.current=value;setOrg(value);
  },[clearPrivate]);
  const loadOrganizations=useCallback(async()=>{
    const preferred=activeOrg.current;
    clearPrivate();activeOrg.current="";setOrg("");setOrganizations([]);
    const current=generation.current;
    try{
      const data=await request<{organizations:Organization[]}>("/v1/organizations");
      if(current!==generation.current||document.visibilityState!=="visible")return;
      const valid=(data.organizations??[]).filter(row=>uuid.test(row.id));
      setOrganizations(valid);const chosen=valid.find(item=>item.id===preferred)??valid[0];if(chosen){activeOrg.current=chosen.id;setOrg(chosen.id);}
    }catch{if(current===generation.current)setError("Для создания мероприятия нужен вход и своя организация.");}
  },[clearPrivate]);
  useEffect(()=>{
    void loadOrganizations();
    const update=()=>void loadOrganizations();
    const visible=()=>{if(document.visibilityState==="visible")update();else clearPrivate();};
    window.addEventListener("apgic:client-session-established",update);window.addEventListener("pageshow",update);document.addEventListener("visibilitychange",visible);
    return()=>{generation.current++;scopeRef.current=null;window.removeEventListener("apgic:client-session-established",update);window.removeEventListener("pageshow",update);document.removeEventListener("visibilitychange",visible);};
  },[loadOrganizations,clearPrivate]);
  const refresh=useCallback(async(expected?:OrganizerScope,target:OrganizerPosition=positionRef.current,recoverPage=false)=>{
    if(!org)return;
    const token=generation.current,requested=org,requestEpoch=++readEpoch.current;
    const current=()=>requestEpoch===readEpoch.current&&token===generation.current&&activeOrg.current===requested&&document.visibilityState==="visible";
    let received=false;
    try{
      const raw=await request<unknown>(organizerPagePath(requested,target),{headers:expected?ownerHeaders(expected):{"X-Live-Organization":requested},signal:AbortSignal.timeout(15000)});
      received=true;
      const data=requireOrganizerPage<LiveEvent>(raw,requested,expected?.identity,target.selected);
      if(!current())return;
      const nextScope=expected??{identity:data.identity_id,organization:requested,generation:token};
      scopeRef.current=nextScope;setScope(nextScope);setItems(data.events);positionRef.current=target;setPosition(target);setNextCursor(data.next_cursor??"");
      if(recoverPage){pendingPage.current=null;setUnconfirmedPage(null);}
    }catch(e){if(current()){
      // A transport failure does not invalidate the unchanged signed owner or
      // the unfinished draft. Hide stale cards/capabilities and require the
      // very same cursor to be read again; authorization or malformed owner
      // evidence still clears all private state as before.
      if(recoverPage&&expected&&!received&&uncertainOrganizerTransition(e)){
        setError("Страница мероприятий пока не подтверждена. Повторите её загрузку без изменения мероприятий.");
      }else{clearPrivate();setError(e instanceof Error?e.message:"Список мероприятий недоступен.");}
    }}
  },[org,clearPrivate]);
  async function movePage(target:OrganizerPosition,retry=false){
   const existing=pendingPage.current;
   if(retry?(!existing||existing.target!==target):!!existing)return;
   const op=begin(undefined,false,retry);if(!op)return;
   const attempt=existing??{scope:op.known,target};
   try{
    if(attempt.scope!==op.known||!op.current())return;
    pendingPage.current=attempt;setUnconfirmedPage(attempt);
    setItems([]);setAttendance({});setMediaPrepared({});setHostGrants({});setParticipants({});
    await refresh(op.known,attempt.target,true);
   }catch(e){op.fail(e)}finally{op.done()}
  }
  useEffect(()=>{void refresh()},[refresh]);
  useEffect(()=>{
    if(!scope||!org||!paid)return;
    let alive=true;
    const current=()=>alive&&scopeRef.current===scope&&generation.current===scope.generation&&document.visibilityState==="visible";
    setProducts([]);setProduct("");setProductOrg("");
    request<{products: Product[]}>(`/v1/organizations/${encodeURIComponent(org)}/products`,{headers:ownerHeaders(scope)})
      .then(r=>{if(current()){setProducts((r.products||[]).filter(p=>p.status==="PUBLISHED"));setProductOrg(org);}})
      .catch(()=>{if(current())setError("Опубликованные продукты организации сейчас недоступны.");});
    return()=>{alive=false;}
  },[scope,org,paid]);
  useEffect(()=>{
    if(!Object.keys(hostGrants).length)return;
    const timer=window.setInterval(()=>setHostGrants(old=>Object.fromEntries(Object.entries(old).filter(([,grant])=>validateGrant(grant)))),1000);
    return()=>window.clearInterval(timer);
  },[hostGrants]);
  function begin(item?:LiveEvent,verifyPending=false,verifyPage=false){
    const known=scopeRef.current;
    if(!known||known.organization!==org||working.current||(pendingLifecycle.current&&!verifyPending)||(pendingPage.current&&!verifyPage)||document.visibilityState!=="visible"||(item&&item.organization_id!==known.organization))return null;
    working.current=true;setBusy(true);setError("");setNotice("");
    const current=()=>scopeRef.current===known&&generation.current===known.generation&&document.visibilityState==="visible";
    const read=<T,>(path:string,init:RequestInit={})=>request<T>(path,{...init,headers:{...init.headers,...ownerHeaders(known)}});
    const fail=(e:unknown)=>{if(current()){
      const status=(e as {status?:number})?.status;
      if(status===401||status===403||status===404){clearPrivate();setError("Доступ организатора не подтверждён. Обновите список мероприятий.");}
      else setError(e instanceof Error?e.message:"Действие не подтверждено.");
    }};
    const done=()=>{if(current()){working.current=false;setBusy(false);}};
    return {known,current,read,fail,done};
  }
  async function confirmCreate(attempt:CreateAttempt,op:NonNullable<ReturnType<typeof begin>>,retry:boolean){
    if(attempt.scope!==op.known||!op.current())return;
    if(!attempt.eventID){
      try{
        const result=await op.read<unknown>(ownerPath(op.known.organization),{method:"POST",signal:AbortSignal.timeout(15000),headers:{"Content-Type":"application/json","Idempotency-Key":attempt.key},body:attempt.body});
        if(!op.current())return;
        attempt.eventID=requireOrganizerCreatedDraft(result,attempt.input,op.known.organization).id;
      }catch(error){
        const status=(error as {status?:number})?.status;
        if(!retry&&op.current()&&(status===400||status===409)){pendingCreate.current=null;setUnconfirmedCreate(false);}
        throw error;
      }
    }
    const selected={after:"",previous:[],selected:attempt.eventID};
    const page=requireOrganizerPage<LiveOrganizerEvent>(await op.read<unknown>(organizerPagePath(op.known.organization,selected),{signal:AbortSignal.timeout(15000)}),op.known.organization,op.known.identity,attempt.eventID);
    if(!op.current())return;
    const result=requireOrganizerCreatedDraft(page.events[0],attempt.input,op.known.organization,attempt.eventID);
    readEpoch.current++;
    clearEventCapabilities();setItems([result]);positionRef.current=selected;setPosition(selected);setNextCursor("");
    pendingCreate.current=null;setUnconfirmedCreate(false);
    setTitle("");setDescription("");setFormat("WEBINAR");setStart("");setDuration(60);setCapacity(25);setPaid(false);setPrice("");setProduct("");
    setNotice(result.price_minor>0?`Платный черновик «${result.title}» сохранён. Публикация, бронирование места и оплата заблокированы до подключения коммерческого контура.`:`Черновик «${result.title}» создан и сохранён.`);
  }
  function createFailure(op:NonNullable<ReturnType<typeof begin>>,error:unknown){
    if(!op.current())return;
    const status=(error as {status?:number})?.status;
    if(!pendingCreate.current||status===401||status===403||status===404){op.fail(error);return;}
    setError("Сохранение черновика не подтверждено. Проверьте тот же запрос; новый черновик пока не создаётся.");
  }
  async function retryCreate(){
    const attempt=pendingCreate.current;if(!attempt)return;
    const op=begin();if(!op)return;
    try{await confirmCreate(attempt,op,true);}catch(error){createFailure(op,error);}finally{op.done()}
  }
  async function submit(e: FormEvent) {
    e.preventDefault();
    if(pendingCreate.current)return;
    const op=begin();if(!op)return;
    try{
      const startDate=new Date(start);
      if(!Number.isFinite(startDate.getTime())||!Number.isFinite(duration)||duration<15||duration>480)throw Error("Проверьте дату и продолжительность.");
      let priceMinor=0;
      if(paid){
        const match=/^(\d{1,9})(?:[.,](\d{1,2}))?$/.exec(price.trim());
        if(!match||productOrg!==org||!products.some(p=>p.id===product))throw Error("Выберите опубликованный продукт этой организации и укажите стоимость.");
        priceMinor=Number(match[1])*100+Number((match[2]||"").padEnd(2,"0"));
        if(!Number.isSafeInteger(priceMinor)||priceMinor<=0||priceMinor>10000000000)throw Error("Стоимость участия должна быть больше нуля и не более 100 000 000 ₽.");
      }
      const input:LiveOrganizerDraftInput={title,description,format,starts_at:startDate.toISOString(),ends_at:new Date(startDate.getTime()+duration*60000).toISOString(),capacity,price_minor:priceMinor,currency:"RUB",...(paid?{product_id:product}:{})};
      const attempt={scope:op.known,input,body:JSON.stringify(input),key:crypto.randomUUID()+crypto.randomUUID()};
      pendingCreate.current=attempt;setUnconfirmedCreate(true);
      await confirmCreate(attempt,op,false);
    }catch(error){createFailure(op,error)}finally{op.done()}
  }
  async function prepareMedia(item:LiveEvent){
    const op=begin(item);if(!op)return;
    try{
      const response=await op.read<{event_id:string;provider_ready:boolean;conference_bound:boolean}>(eventAction(item.id,"prepare-media"),{method:"POST"});
      if(!op.current())return;
      if(response.event_id!==item.id||!response.provider_ready||!response.conference_bound)throw Error("UCR не подтвердил готовность комнаты.");
      setMediaPrepared(x=>({...x,[item.id]:true}));setNotice("UCR-комната создана и проверена. Теперь можно управлять мероприятием.");
    }catch(e){op.fail(e)}finally{op.done()}
  }
  async function hostJoin(item:LiveEvent){
    const op=begin(item);if(!op)return;
    setHostGrants(x=>{const next={...x};delete next[item.id];return next});
    try{
      const grant=await op.read<MediaGrant>(eventAction(item.id,"join"),{method:"POST"});
      if(!op.current())return;
      if(!validateGrant(grant))throw Error("Защищённый доступ ведущего не подтверждён.");
      setHostGrants(x=>({...x,[item.id]:grant}));
    }catch(e){op.fail(e)}finally{op.done()}
  }
  async function openHostMedia(item:LiveEvent,grant:MediaGrant){
    const op=begin(item);if(!op)return;
    try{
      const data=requireOrganizerPage<LiveEvent>(await op.read<unknown>(organizerPagePath(op.known.organization,{after:"",previous:[],selected:item.id})),op.known.organization,op.known.identity,item.id);
      if(!op.current())return;
      if(!data.events.some(event=>event.id===item.id&&["PUBLISHED","LIVE"].includes(event.state)&&event.price_minor===0)||!validateGrant(grant))throw Error("Защищённый вход ведущего больше не подтверждён.");
      setHostGrants(x=>{const next={...x};delete next[item.id];return next});
      // Like attendee entry, the short-lived capability is not exposed as a
      // reusable DOM link. The actual click follows a fresh signed owner read.
      const link=document.createElement("a");link.href=grant.join_url;link.referrerPolicy="no-referrer";link.rel="noreferrer";document.body.appendChild(link);link.click();link.remove();
    }catch(error){if(op.current())setHostGrants(x=>{const next={...x};delete next[item.id];return next});op.fail(error)}
    finally{op.done()}
  }
  async function loadParticipants(item:LiveEvent){
    const op=begin(item);if(!op)return;
    try{
      const result=await op.read<{identities:string[]}>(eventAction(item.id,"participants"));
      if(!op.current())return;
      if(!Array.isArray(result.identities)||result.identities.some(id=>!uuid.test(id)))throw Error("Список участников не подтверждён.");
      setParticipants(x=>({...x,[item.id]:result.identities}));
    }catch(e){op.fail(e)}finally{op.done()}
  }
  async function moderate(item:LiveEvent,identity:string,action:"mute"|"remove"){
    const op=begin(item);if(!op)return;
    try{
      const result=await op.read<{confirmed:boolean;action:string}>(eventAction(item.id,"moderate"),{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({identity_id:identity,action})});
      if(!op.current())return;
      if(!result.confirmed||result.action!==action)throw Error("Действие модерации не подтверждено.");
      if(action==="remove")setParticipants(x=>({...x,[item.id]:(x[item.id]??[]).filter(id=>id!==identity)}));
      setNotice(action==="mute"?"UCR подтвердил отключение микрофона.":"UCR удалил участника из комнаты; повторный доступ заблокирован.");
    }catch(e){op.fail(e)}finally{op.done()}
  }
  async function inspectAttendance(item:LiveEvent,sync=false){
    const op=begin(item);if(!op)return;
    setAttendance(previous=>{const next={...previous};delete next[item.id];return next;});
    try{
      if(sync){
        const result=requireOrganizerAttendanceSync(await op.read<unknown>(eventAction(item.id,"attendance/sync"),{method:"POST"}));
        if(!op.current())return;
        setNotice(`Проверка текущего списка (${result.registered} участников): медиасервис подтвердил участие ${result.provider_verified_attendees}. Отсутствие подтверждения не доказывает отсутствия участия.`);
      }
      const stats=requireOrganizerAttendance(await op.read<unknown>(`/v1/organizations/${encodeURIComponent(org)}/live-events/${encodeURIComponent(item.id)}/attendance/owner-v1`),item.id);
      if(op.current())setAttendance(x=>({...x,[item.id]:stats}));
    }catch(e){op.fail(e)}finally{op.done()}
  }
  function clearEventCapabilities(){
    setHostGrants({});setParticipants({});setMediaPrepared({});setAttendance({});
  }
  async function changeFreeLifecycle(item:LiveEvent,action:string,readOnly=false){
    const op=begin(item,readOnly);if(!op)return;
    const existing=pendingLifecycle.current;
    try{
      const target=freeOrganizerTarget(item,action);
      if(!readOnly&&(existing||!target))return;
      const attempt=readOnly?existing:{scope:op.known,event:item,target:target!};
      if(!attempt||attempt.scope!==op.known||attempt.event.id!==item.id||!op.current())return;
      // Suppress stale media capabilities as soon as the mutation is in doubt.
      // No automatic repeat of the POST or external media lifecycle.
      pendingLifecycle.current=attempt;setUnconfirmedLifecycle(attempt);clearEventCapabilities();
      let updated:LiveEvent|undefined;
      if(!readOnly){
        try{
          updated=requireFreeOrganizerTransition(await op.read<unknown>(eventAction(item.id,action),{method:"POST",signal:AbortSignal.timeout(15000)}),attempt.event,attempt.target);
        }catch(error){
          if(!op.current())return;
          if(!uncertainOrganizerTransition(error)){
            pendingLifecycle.current=null;setUnconfirmedLifecycle(null);throw error;
          }
        }
      }
      if(!op.current())return;
      if(!updated){
        const selected=organizerPagePath(op.known.organization,{after:"",previous:[],selected:item.id});
        updated=readFreeOrganizerTransition(await op.read<unknown>(selected,{signal:AbortSignal.timeout(15000)}),attempt.event,op.known.identity,attempt.target);
      }
      if(!op.current())return;
      pendingLifecycle.current=null;setUnconfirmedLifecycle(null);
      setItems(previous=>previous.map(row=>row.id===updated!.id?updated!:row));
      setNotice(`«${updated.title}»: состояние ${updated.state} подтверждено сервером.`);
    }catch(error){
      if(!op.current())return;
      if(pendingLifecycle.current){
        const status=(error as {status?:number})?.status;
        if(status===401||status===403||status===404){op.fail(error);return;}
        setError("Изменение мероприятия не подтверждено. Проверьте состояние того же мероприятия, не повторяя действие.");
      }else op.fail(error);
    }finally{op.done()}
  }
  async function change(item:LiveEvent,action:string){
    if(pendingLifecycle.current)return;
    if(freeOrganizerTarget(item,action))return changeFreeLifecycle(item,action);
    const op=begin(item);if(!op)return;
    try{
      const updated=await op.read<LiveEvent>(eventAction(item.id,action),{method:"POST"});
      if(!op.current())return;
      if(updated.id!==item.id||updated.organization_id!==org)throw Error("Изменение мероприятия не подтверждено.");
      clearEventCapabilities();
      setNotice(`«${updated.title}»: состояние ${updated.state} подтверждено сервером.`);
      await refresh(op.known);
    }catch(e){op.fail(e)}finally{op.done()}
  }

  return <main className="site-shell">
    <header className="site-header">
      <Link className="brand" href="/"><span className="brand-mark">A</span> APGIC</Link>
      <nav className="top-nav" aria-label="Разделы">
        <Link href="/organization">Организация</Link>
        <Link href="/live-events">Афиша</Link>
      </nav>
    </header>
    <section className="live-events-panel">
      <p className="section-kicker">Организатору</p>
      <h1>Групповые мероприятия</h1>
      <p>Встречи принадлежат организации. Публикация требует подтверждённого SFU-провайдера;
        платные предложения можно сохранять в закрытых черновиках. Продажа и бронирование мест пока недоступны.</p>
      {organizations.length > 0 && <label className="live-org-selector">Организация
        <select value={org} onChange={e => selectOrg(e.target.value)}>
          {organizations.map(x => <option key={x.id} value={x.id}>{x.name}</option>)}
        </select>
      </label>}
      <h2>Ваши мероприятия</h2>
      {scope&&!unconfirmedPage&&(position.selected||position.previous.length>0||nextCursor)&&<nav aria-label="Страницы мероприятий" className="live-action-row">
       {position.selected?<button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void movePage(firstOrganizerPosition())}>Вернуться к списку мероприятий</button>:<>
        <span>Страница {position.previous.length+1}</span>
        {position.previous.length>0&&<button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void movePage({after:position.previous.at(-1)??"",previous:position.previous.slice(0,-1),selected:""})}>Предыдущие мероприятия</button>}
        {nextCursor&&<button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void movePage({after:nextCursor,previous:[...position.previous,position.after],selected:""})}>Следующие мероприятия</button>}
       </>}
      </nav>}

      {scope&&unconfirmedPage&&<div role="status" className="live-action-row"><p>Проверяется запрошенная страница мероприятий. Поля черновика сохранены.</p><button type="button" disabled={busy} onClick={()=>void movePage(unconfirmedPage.target,true)}>Повторить загрузку страницы мероприятий</button></div>}
      {scope&&!unconfirmedPage&&items.length===0&&<p>Пока нет сохранённых мероприятий.</p>}
      {!scope&&<p role="status">Полномочия организатора не подтверждены.</p>}
      {org&&!scope&&<button type="button" onClick={()=>void refresh()}>Обновить мероприятия</button>}
      <ul className="live-events-grid">{scope&&scope.organization===org&&items.map(item => {
        const paidEvent = item.price_minor > 0;
        const blocked = paidEvent && !item.paid_reservations_enabled;
        const next = blocked || (paidEvent && item.state !== "DRAFT") ? undefined : transitions[item.state];
        return <li key={item.id} className="live-event-card">
          <h3><Link href={`/live-events/${encodeURIComponent(item.id)}`}>{item.title}</Link></h3>
          <p>Состояние: <strong>{item.state}</strong></p>
          {unconfirmedLifecycle?.event.id===item.id&&<div role="status"><p>Последнее сохранённое состояние. Новое пока не подтверждено.</p>
            <button type="button" disabled={busy} onClick={()=>void changeFreeLifecycle(item,"",true)}>Проверить состояние мероприятия</button></div>}
          <p>Начало: {new Date(item.starts_at).toLocaleString("ru-RU")}</p>
          <p>Зарегистрировано: {item.registered} из {item.capacity}</p>
          {paidEvent && <p role="status">Стоимость: {new Intl.NumberFormat("ru-RU",{style:"currency",currency:"RUB"}).format(item.price_minor/100)}. {blocked?"Оплата и резервирование недоступны.":"Только временное резервирование мест; оплата, регистрация и эфир недоступны."} Резервов: {item.reserved||0}.</p>}
          <div className="live-action-row">
            {blocked && item.state==="DRAFT" && item.reservation_release_available && <button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void change(item,"enable-reservation-only")}>Разрешить только временное резервирование (без оплаты)</button>}
            {!blocked && (item.state==="DRAFT"||item.state==="PUBLISHED"||item.state==="LIVE") &&
             <button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void prepareMedia(item)}>Проверить и привязать UCR-комнату</button>}
            {!paidEvent && (item.state==="PUBLISHED"||item.state==="LIVE") &&
             <button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void hostJoin(item)}>Войти ведущим</button>}
            {(item.state==="PUBLISHED"||item.state==="LIVE"||item.state==="COMPLETED") &&
             <button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void inspectAttendance(item,true)}>Обновить посещаемость из UCR</button>}
            {(item.state==="PUBLISHED"||item.state==="LIVE") &&
             <button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void loadParticipants(item)}>Управление участниками</button>}
            {next && <button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={() => void change(item, next.action)}>{next.label}</button>}
            <button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={() => void inspectAttendance(item)}>Посещаемость</button>
            {(item.state === "DRAFT" || item.state === "PUBLISHED" || item.state === "LIVE") &&
              <button type="button" disabled={busy||!!unconfirmedLifecycle||(paidEvent&&item.registered>0&&!item.paid_cancel_available)} onClick={() => void change(item, "cancel")}>Отменить мероприятие</button>}
          </div>
          {paidEvent&&item.registered>0&&item.state==="PUBLISHED"&&<p>Отмена оплаченного мероприятия возможна только до окна подключения (за 15 минут до начала) при отсутствии подтверждённого участия. {item.paid_cancel_available?"При отмене будут запрошены полные возвраты по исходным платежам.":"Автоматическая отмена пока недоступна."}</p>}
          {paidEvent&&item.state==="CANCELLED"&&<div role="status"><p>Мероприятие отменено в APGIC. Закрытие внешней медиакомнаты отдельно не подтверждено.</p>
            <p>Возвраты: запрошено {item.organizer_refund_requested||0}; требуют банковского подтверждения {item.organizer_refund_unconfirmed||0}; подтверждено {item.organizer_refund_confirmed||0}.</p></div>}
          {participants[item.id]&&<div aria-label="Модерация участников">
            <p>Регистраций в списке: {participants[item.id].length}</p>
            {participants[item.id].map(identity=><div key={identity} className="live-action-row">
             <code>{identity}</code>
             <button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void moderate(item,identity,"mute")}>Отключить микрофон</button>
             <button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void moderate(item,identity,"remove")}>Удалить из эфира</button>
            </div>)}
           </div>}
          {mediaPrepared[item.id]&&<p role="status">UCR-медиасервис подтвердил комнату.</p>}
          {hostGrants[item.id]&&validateGrant(hostGrants[item.id])&&<p role="status">
            <button type="button" disabled={busy||!!unconfirmedLifecycle} onClick={()=>void openHostMedia(item,hostGrants[item.id])}>
              Открыть групповую медиасессию ведущего
            </button>
          </p>}
          {attendance[item.id] && <div role="status">{organizerAttendanceLines(attendance[item.id]).map(line=><p key={line}>{line}</p>)}<p>События подключения не подтверждают медиаучастие. Это не протокол видеозаписи.</p></div>}
        </li>;
      })}</ul>
      <h2>Создать мероприятие</h2>
      <form className="live-form" onSubmit={e => void submit(e)}>
        <fieldset disabled={busy||unconfirmedCreate||!!unconfirmedPage} style={{display:"grid",gridTemplateColumns:"repeat(auto-fit,minmax(min(100%,280px),1fr))",gap:"1rem",gridColumn:"1 / -1",border:0,padding:0,margin:0,minWidth:0}}>
        <label>Название<input required minLength={5} maxLength={160} value={title} onChange={e => setTitle(e.target.value)} /></label>
        <label>Описание<textarea maxLength={4000} value={description} onChange={e => setDescription(e.target.value)} /></label>
        <label>Формат<select value={format} onChange={e => setFormat(e.target.value as LiveOrganizerDraftInput["format"])}>
          <option value="WEBINAR">Вебинар</option>
          <option value="GROUP">Групповая встреча</option>
          <option value="WORKSHOP">Мастер-класс</option>
          <option value="QA">Вопросы и ответы</option>
          <option value="CONFERENCE">Конференция</option>
        </select></label>
        <label>Начало<input required type="datetime-local" value={start} onChange={e => setStart(e.target.value)} /></label>
        <label>Продолжительность, минут<input type="number" min={15} max={480} required value={duration} onChange={e => setDuration(Number(e.target.value))} /></label>
        <label>Мест<input type="number" min={2} max={1000} required value={capacity} onChange={e => setCapacity(Number(e.target.value))} /></label>
        <label>Участие<select value={paid ? "PAID" : "FREE"} onChange={e => setPaid(e.target.value === "PAID")}><option value="FREE">Бесплатно</option><option value="PAID">Платный черновик (без продаж)</option></select></label>
        {paid && <>
          <label>Опубликованный продукт<select required value={product} onChange={e => setProduct(e.target.value)}><option value="">Выберите продукт</option>{products.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}</select></label>
          {productOrg === org && products.length===0 && <p>Сначала создайте и опубликуйте отдельный продукт в <Link href="/organization">кабинете организации</Link>.</p>}
          <label>Стоимость участия, ₽<input required inputMode="decimal" value={price} onChange={e => setPrice(e.target.value)} /></label>
          <p>Используйте отдельный продукт, не связанный с курсом, консультацией или другим активным мероприятием. Цена закрепляется за этим черновиком. Деньги не списываются, место не резервируется, публикация недоступна.</p>
        </>}
        </fieldset>
        <button disabled={busy || unconfirmedCreate || !!unconfirmedLifecycle || !!unconfirmedPage || !scope || scope.organization!==org || (paid && (productOrg!==org || !product))} type="submit">Создать черновик</button>
      </form>
      {unconfirmedCreate&&<div className="live-action-row" role="status"><p>Поля черновика сохранены до проверки исходного запроса.</p><button type="button" disabled={busy||!!unconfirmedLifecycle||!!unconfirmedPage} onClick={()=>void retryCreate()}>Проверить создание черновика</button></div>}
      {notice && <p role="status">{notice}</p>}
      {error && <p role="alert">{error}</p>}
    </section>
  </main>;
}
