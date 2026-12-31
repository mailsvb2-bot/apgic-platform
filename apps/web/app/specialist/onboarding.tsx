"use client";

import { FormEvent, useEffect, useRef, useState } from "react";
import {confirmSpecialistOffer,confirmSpecialistOfferPause,specializeOfferIntent,type SpecialistOffer,type SpecialistOfferIntent} from "../../../../packages/contracts/src/specialist-offer-receipt";
import {parseSchedulePolicy,SPECIALIST_SCHEDULE_IDENTITY_HEADER} from "../../../../packages/contracts/src/specialist-calendar";
import { SpecialistPublicEditor } from "./public-editor";

import {beginOnboardingSession,confirmOnboarding,onboardingOwnerChanged,readOnboarding,type OnboardingAction,type OnboardingScope,type SpecialistProfile as Profile} from "../../../../packages/contracts/src/specialist-onboarding";

type BookableOffer = SpecialistOffer;
type OwnedProduct = {
  id: string;
  name: string;
  status: "DRAFT" | "PUBLISHED";
};

type OwnedOrganization = {
  id: string;
  name: string;
};

const topicNames: Record<string, string> = {
  anxiety: "Тревога и стресс",
  sleep: "Сон",
  relationships: "Отношения",
  career: "Карьера и работа",
};

export type SpecialistOnboardingSection = "profile" | "about" | "topics" | "documents" | "publication" | "offers";
export function SpecialistOnboarding({activeSection,onNavigate,onOpenCalendar}:{
 activeSection:SpecialistOnboardingSection;
 onNavigate:(section:SpecialistOnboardingSection)=>void;
 onOpenCalendar:(offer:string)=>void;
}) {
  const [profile, setProfile] = useState<Profile | null>(null);
  const [displayName, setDisplayName] = useState("");
  const [professionCode, setProfessionCode] = useState("PSYCHOLOGIST");
  const [topicID, setTopicID] = useState("anxiety");
  const [evidenceKind, setEvidenceKind] = useState("DIPLOMA");
  const [evidenceReference, setEvidenceReference] = useState("");
  const [evidenceFile, setEvidenceFile] = useState<File|null>(null);
  function clearEvidenceFile() {
    setEvidenceFile(null);
    const input = document.getElementById("evidence-file");
    if (input instanceof HTMLInputElement) input.value = "";
  }
  const [notice, setNotice] = useState("Создайте профиль, чтобы начать подключение.");
  const [busy, setBusy] = useState(false);
  const [onboardingReady,setOnboardingReady]=useState(false);
  const scopeRef=useRef<OnboardingScope|null>(null),lastOwner=useRef<string|null|undefined>(undefined);
  const profileEpoch=useRef(0),profileLock=useRef(false),ownSessionEvent=useRef(false);

  const [bookableOffers, setBookableOffers] = useState<BookableOffer[]>([]);
  const [ownedProducts, setOwnedProducts] = useState<OwnedProduct[]>([]);
  const [selectedProductID, setSelectedProductID] = useState("");
  const [selectedOfferID, setSelectedOfferID] = useState("");
  const [priceRub, setPriceRub] = useState("");
  const [offerTopic,setOfferTopic]=useState("");
  const [offerOwner,setOfferOwner]=useState("");
  const [pendingOffer,setPendingOffer]=useState<SpecialistOfferIntent|null>(null);
  const [pendingPause,setPendingPause]=useState<SpecialistOffer|null>(null);
  const offerEpoch=useRef(0),offerLock=useRef(false);
  const ownerRef=useRef("");
  const clearOffers=(forget=true)=>{offerEpoch.current++;ownerRef.current="";setOfferOwner("");setOwnedProducts([]);setBookableOffers([]);if(forget){setSelectedProductID("");setSelectedOfferID("");setPendingOffer(null);setPendingPause(null);setOfferTopic("");setPriceRub("");}};
  const profileUnsaved=profile!==null&&(displayName!==profile.display_name||professionCode!==profile.profession_code);

  function clearProfileScope(clearDraft:boolean){
    ++profileEpoch.current;profileLock.current=false;scopeRef.current=null;setOnboardingReady(false);setBusy(false);setProfile(null);clearOffers();
    if(clearDraft){lastOwner.current=undefined;setDisplayName("");setProfessionCode("PSYCHOLOGIST");setTopicID("anxiety");setEvidenceKind("DIPLOMA");setEvidenceReference("");clearEvidenceFile();}
  }
  useEffect(() => {
    void loadProfile();
    const session=()=>{if(ownSessionEvent.current)return;clearProfileScope(true);void loadProfile()};
    const visibility=()=>{if(document.visibilityState!=="visible")clearProfileScope(true);else void loadProfile()};
    window.addEventListener("apgic:client-session-established",session);
    document.addEventListener("visibilitychange",visibility);
    return()=>{profileEpoch.current++;offerEpoch.current++;window.removeEventListener("apgic:client-session-established",session);document.removeEventListener("visibilitychange",visibility);};
  }, []);

  useEffect(() => {
    if(!profile||activeSection!=="offers")return;
    const visibility=()=>{if(document.visibilityState==="visible")void loadBookableWorkspace();else clearOffers(false);};
    void loadBookableWorkspace();
    document.addEventListener("visibilitychange",visibility);
    return()=>{offerEpoch.current++;document.removeEventListener("visibilitychange",visibility);};
  }, [profile?.id,profile?.identity_id,activeSection]);

  function onboardingRequest(path:string,init:RequestInit={}){
    return fetch(path,{...init,credentials:"include",cache:"no-store",redirect:"error",signal:AbortSignal.timeout(15000)});
  }
  function installScope(value:OnboardingScope,fillProfile:boolean){
    scopeRef.current=value;lastOwner.current=value.identity;setOnboardingReady(true);setProfile(value.profile);
    if(fillProfile&&value.profile){setDisplayName(value.profile.display_name);setProfessionCode(value.profile.profession_code);}
  }
  async function loadProfile(){
    if(profileLock.current)return;
    const epoch=++profileEpoch.current,current=()=>epoch===profileEpoch.current&&document.visibilityState==="visible";
    setOnboardingReady(false);
    try{
      const loaded=await readOnboarding(onboardingRequest,scopeRef.current?.identity??undefined);
      if(!current())return;
      if(lastOwner.current!==undefined&&lastOwner.current!==loaded.identity){setDisplayName("");setProfessionCode("PSYCHOLOGIST");setEvidenceReference("");clearEvidenceFile();clearOffers();}
      installScope(loaded,true);setNotice(loaded.profile?"Профиль загружен.":"Создайте профиль, чтобы начать подключение.");
    }catch(error){if(!current())return;clearProfileScope(onboardingOwnerChanged(error));setNotice(error instanceof Error?error.message:"Не удалось подтвердить профиль. Обновите кабинет.");}
  }
  async function runOnboarding(action:OnboardingAction,path:string,init:RequestInit,success:string){
    const scope=scopeRef.current;if(!scope||profileLock.current||action.kind!=="profile"&&!scope.profile)return false;
    const epoch=++profileEpoch.current,current=()=>epoch===profileEpoch.current&&document.visibilityState==="visible";
    profileLock.current=true;setBusy(true);setNotice("Подтверждаем действие…");
    try{
      let owner=scope.identity;
      if(!owner){if(action.kind!=="profile")return false;const started=await beginOnboardingSession(onboardingRequest,current);if(!current()||!started.identity)return false;owner=started.identity;installScope(started,false);
        ownSessionEvent.current=true;try{window.dispatchEvent(new Event("apgic:client-session-established"));}finally{ownSessionEvent.current=false;}}
      const outcome=await confirmOnboarding(onboardingRequest,owner,action,path,init,current);
      if(!current())return false;installScope(outcome.scope,action.kind==="profile");
      setNotice(outcome.acknowledged?success:"Точное текущее состояние подтверждено сервером; исходный ответ не подтверждён.");return true;
    }catch(error){if(!current())return false;
      const status=(error as {status?:number}|null)?.status;
      if(onboardingOwnerChanged(error)){clearProfileScope(true);}
      else if(!(typeof status==="number"&&status>=400&&status<500)){clearProfileScope(false);}
      setNotice(error instanceof Error?error.message:"Данные не подтверждены сервером. Обновите профиль перед повтором.");return false;
    }finally{if(current()){profileLock.current=false;setBusy(false);}}
  }
  function jsonMutation(method:string,body:unknown):RequestInit{return {method,headers:{"Content-Type":"application/json"},body:JSON.stringify(body)}}
  async function saveProfile(event: FormEvent){event.preventDefault();await runOnboarding({kind:"profile",name:displayName,profession:professionCode},"/v1/specialist/profile/confirmed-owner",jsonMutation("PUT",{display_name:displayName,profession_code:professionCode}),"Профиль сохранён. В каталоге вы отображаетесь со статусом «Специализация не подтверждена». Чтобы получить подтверждение и возможность записи, добавьте направления и документы.");}
  async function declareCapability(){await runOnboarding({kind:"capability",topic:topicID},"/v1/specialist/capabilities/confirmed-owner",jsonMutation("POST",{topic_id:topicID}),"Направление добавлено как SELF_DECLARED — это ещё не верификация.");}
  async function submitEvidence(event: FormEvent){
    event.preventDefault();const expected=scopeRef.current,epoch=profileEpoch.current;const current=()=>profileEpoch.current===epoch&&scopeRef.current===expected&&document.visibilityState==="visible";
    if(!expected?.profile||profileLock.current)return;
    if(evidenceFile){
      if(evidenceFile.size>5*1024*1024||evidenceFile.size===0){setNotice("Выберите непустой файл до 5 МБ.");return;}
      const file=evidenceFile,topic=topicID,kind=evidenceKind;let digest:string;
      try{digest=Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256",await file.arrayBuffer())),b=>b.toString(16).padStart(2,"0")).join("");}catch{if(current())setNotice("Не удалось подтвердить выбранный файл.");return;}
      if(!current())return;
      const params=new URLSearchParams({topic_id:topic,kind});
      const confirmed=await runOnboarding({kind:"evidence",topic,evidenceKind:kind,reference:"private-document:"+digest},"/v1/specialist/evidence/document/confirmed-owner?"+params,{method:"POST",headers:{"Content-Type":"application/octet-stream"},body:file},"Файл сохранён и передан на независимую проверку.");
      if(confirmed){clearEvidenceFile();setEvidenceReference("");}return;
    }
    const confirmed=await runOnboarding({kind:"evidence",topic:topicID,evidenceKind,reference:evidenceReference},"/v1/specialist/evidence/confirmed-owner",jsonMutation("POST",{topic_id:topicID,kind:evidenceKind,reference:evidenceReference}),"Подтверждение принято и отправлено на review. Публикация пока заблокирована.");
    if(confirmed)setEvidenceReference("");
  }
  async function publish(){await runOnboarding({kind:"publish",topic:topicID},"/v1/specialist/publish/confirmed-owner",jsonMutation("POST",{topic_id:topicID}),"Направление опубликовано и может участвовать в подборе.");}
  async function unpublish(){await runOnboarding({kind:"unpublish",topic:topicID},"/v1/specialist/unpublish/confirmed-owner",jsonMutation("POST",{topic_id:topicID}),"Направление снято с публикации.");}

  async function offerRequest(path:string,body:unknown|undefined,headers:Record<string,string>){
    const res=await fetch(path,{method:body===undefined?"GET":"POST",credentials:"include",cache:"no-store",redirect:"error",headers:{"Content-Type":"application/json",...headers},body:body===undefined?undefined:JSON.stringify(body),signal:AbortSignal.timeout(15000)});
    const value=await res.json().catch(()=>({}));if(!res.ok)throw Object.assign(Error(value.message_safe||"Не удалось подтвердить предложение."),{status:res.status});return value;
  }
  async function loadBookableWorkspace() {
    const owner=profile?.identity_id;if(!owner)return;
    const generation=++offerEpoch.current;
    const current=()=>generation===offerEpoch.current&&document.visibilityState==="visible";
    try{
      const headers={[SPECIALIST_SCHEDULE_IDENTITY_HEADER]:owner};
      const response=await fetch("/v1/specialist/offers",{cache:"no-store",credentials:"include",headers});
      if(!response.ok)throw Error("Не удалось подтвердить предложения специалиста.");
      const body=await response.json() as {offers:BookableOffer[]};
      if(!Array.isArray(body.offers))throw Error("Не удалось подтвердить предложения специалиста.");
      const orgResponse=await fetch("/v1/organizations",{cache:"no-store",credentials:"include"});
      const orgs=orgResponse.ok?(await orgResponse.json() as {organizations:OwnedOrganization[]}).organizations??[]:[];
      const responses=await Promise.all(orgs.map(async org=>{
       const result=await fetch(`/v1/organizations/${encodeURIComponent(org.id)}/products`,{cache:"no-store",credentials:"include"});
       if(!result.ok)return [];
       const values=await result.json() as {products:OwnedProduct[]};
       return (values.products??[]).filter(product=>product.status==="PUBLISHED");
      }));
      const policyReply=await fetch("/v1/specialist/schedule-policy",{cache:"no-store",credentials:"include",headers});
      if(!policyReply.ok||!parseSchedulePolicy(await policyReply.json(),owner))throw Error("Сессия специалиста изменилась.");
      if(!current())return;
      ownerRef.current=owner;setOfferOwner(owner);setBookableOffers(body.offers);
      setSelectedOfferID(previous=>body.offers.some(o=>o.id===previous&&o.state==="ACTIVE")?previous:body.offers.find(o=>o.state==="ACTIVE")?.id??"");
      const published=responses.flat();setOwnedProducts(published);
      setSelectedProductID(previous=>published.some(p=>p.id===previous)?previous:published[0]?.id??"");
      setOfferTopic(previous=>profile.published_topics.includes(previous)?previous:profile.published_topics[0]??"");
    }catch(error){if(current()){clearOffers();setNotice(error instanceof Error?error.message:"Не удалось загрузить предложения.");}}
  }
  function applyOffer(item:BookableOffer){
    setBookableOffers(previous=>[...previous.filter(o=>o.id!==item.id),item]);setSelectedOfferID(item.state==="ACTIVE"?item.id:"");
  }
  async function recoverOffer(event?:FormEvent,readOnly=false,retry=false){
    event?.preventDefault();
    const owner=offerOwner;if(!owner||owner!==profile?.identity_id||offerLock.current)return;
    let intent=pendingOffer;
    if(!intent){
      if(readOnly||retry)return;
      const major=Number(priceRub.replace(",",".").trim());
      try{intent=specializeOfferIntent(owner,crypto.randomUUID(),selectedProductID,offerTopic,Math.round(major*100));}
      catch(error){setNotice(error instanceof Error?error.message:"Проверьте цену.");return;}
    }
    if(intent.owner!==owner||(pendingOffer&&!readOnly&&!retry))return;
    const generation=offerEpoch.current,current=()=>generation===offerEpoch.current&&ownerRef.current===owner&&document.visibilityState==="visible";
    offerLock.current=true;setBusy(true);setPendingOffer(intent);
    try{
      const item=await confirmSpecialistOffer(offerRequest,intent,current,readOnly);
      if(!item||!current())return;
      applyOffer(item);setPendingOffer(null);
      setNotice(item.state==="ACTIVE"?"Предложение подтверждено сервером. Добавьте свободное время в расписании.":"Запрос подтверждён, но предложение уже остановлено. Новую версию необходимо создать явно.");
    }catch(error){if(!current())return;const status=(error as {status?:number})?.status;
     if(status===401||status===403){clearOffers();setNotice("Сессия специалиста изменилась.");return;}
     if([400,409,422].includes(status??0)&&!readOnly){setPendingOffer(null);setNotice(error instanceof Error?error.message:"Предложение отклонено.");return;}
     setNotice("Сохранение не подтверждено. Проверьте этот запрос без повторной записи или повторите только тот же запрос.");
    }finally{offerLock.current=false;setBusy(false)}
  }
  async function pausePricedOffer(readOnly=false){
    const owner=offerOwner,item=pendingPause??bookableOffers.find(o=>o.id===selectedOfferID&&o.state==="ACTIVE");
    if(!owner||owner!==profile?.identity_id||!item||offerLock.current||pendingOffer)return;
    const generation=offerEpoch.current,current=()=>generation===offerEpoch.current&&ownerRef.current===owner&&document.visibilityState==="visible";
    offerLock.current=true;setBusy(true);setPendingPause(item);
    try{const actual=await confirmSpecialistOfferPause(offerRequest,owner,item,current,readOnly);
      if(!actual||!current())return;
      applyOffer(actual);setPendingPause(null);
      setNotice(actual.state==="PAUSED"?"Предложение остановлено. Исторические записи и цены сохранены.":"Остановка пока не подтверждена: предложение активно. Можно повторить явно.");
    }catch(error){if(!current())return;
      if([401,403].includes((error as {status?:number})?.status??0)){clearOffers();setNotice("Сессия специалиста изменилась.");return;}
      setNotice("Остановка не подтверждена. Проверьте состояние точного предложения без повторной записи.");
    }finally{offerLock.current=false;setBusy(false)}
  }

  return (
    <section className="specialist-onboarding" id="onboarding" aria-labelledby="onboarding-title">
      <div className="specialist-onboarding-heading">
        <p className="section-kicker">Ваши профессиональные данные</p>
        <h2 id="onboarding-title">{activeSection==="profile"?"Мой профиль":activeSection==="about"?"О себе":activeSection==="topics"?"Направления":activeSection==="documents"?"Документы":activeSection==="publication"?"Публикация":"Услуги и свободное время"}</h2>
        <p>Каждое изменение сохраняется через APGIC. Заявленные направления не становятся проверенными без независимой проверки.</p>
      </div>

      {profile ? <section className="panel specialist-profile-summary" aria-label="Кабинет специалиста" hidden={activeSection!=="profile"}>
        <div className="specialist-profile-summary-head">
          <div><h3>{profile.display_name}</h3><p>{profile.profession_code === "PSYCHOLOGIST" ? "Психолог" : profile.profession_code === "CAREER_COACH" ? "Карьерный консультант" : "Специалист"}</p></div>
          <span role="status" className="specialist-profile-status">{profile.published_topics.length > 0 ? "Опубликованы проверенные направления" : "Специализация не подтверждена"}</span>
        </div>
        <div className="specialist-profile-summary-foot">
          <p>Проверка: <strong>{profile.review_state}</strong> · Опубликованные направления: <strong>{profile.published_topics.length ? profile.published_topics.map(t=>topicNames[t]||t).join(", ") : "пока нет"}</strong></p>
          <a href={`/specialist/${encodeURIComponent(profile.id)}`}>Посмотреть публичную карточку ↗</a>
        </div>
      </section> : null}
      <div className="specialist-workspace">
        <p className="onboarding-notice" role="status" aria-live="polite">{notice}</p>
        {!onboardingReady&&<button type="button" disabled={busy} onClick={()=>void loadProfile()}>Обновить профиль</button>}

        <form className="panel specialist-form" id="specialist-profile" onSubmit={saveProfile} hidden={activeSection!=="profile"}>
          <h3>Основная информация</h3>
          <p className="form-help">Эти сведения попадут в публичную карточку после проверки.</p>
          <label htmlFor="specialist-name">Имя для публичного профиля</label>
          <input
            id="specialist-name"
            value={displayName}
            onChange={(event) => setDisplayName(event.target.value)}
            placeholder="Например, Анна Петрова"
            required
          />
          <label htmlFor="specialist-profession">Профессия</label>
          <select
            id="specialist-profession"
            value={professionCode}
            onChange={(event) => setProfessionCode(event.target.value)}
          >
            <option value="PSYCHOLOGIST">Психолог</option>
            <option value="CAREER_COACH">Карьерный консультант</option>
          </select>
          {profileUnsaved&&<p className="specialist-unsaved" role="status">Есть несохранённые изменения</p>}
          <button type="submit" disabled={busy||!onboardingReady}>Сохранить профиль</button>
          {profile&&<button type="button" className="specialist-next" onClick={()=>onNavigate("about")}>Далее: о себе →</button>}
        </form>

        {profile && (
          <>
            <div className="specialist-form-screen" hidden={activeSection!=="about"}>
              <SpecialistPublicEditor identity={profile.identity_id} profileID={profile.id}/>
              <div className="specialist-next-actions"><button type="button" onClick={()=>onNavigate("topics")}>Далее: направления →</button></div>
            </div>
            <section className="panel specialist-form" id="specialist-topics" aria-labelledby="capability-title" hidden={activeSection!=="topics"}>
              <h3 id="capability-title">Направления работы</h3>
              <label htmlFor="specialist-topic">Направление</label>
              <select id="specialist-topic" value={topicID} onChange={(event) => setTopicID(event.target.value)}>
                {Object.entries(topicNames).map(([value, label]) => (
                  <option key={value} value={value}>{label}</option>
                ))}
              </select>
              <button type="button" onClick={declareCapability} disabled={busy||!onboardingReady}>Добавить направление</button>
              <ul className="specialist-state-list">
                {profile.capabilities.map((capability) => (
                  <li key={capability.topic_id}>
                    <strong>{topicNames[capability.topic_id] || capability.topic_id}</strong>
                    <span>{capability.evidence_state} · {capability.verification_state}</span>
                  </li>
                ))}
              </ul>
              <button type="button" className="specialist-next" onClick={()=>onNavigate("documents")}>Далее: документы →</button>
            </section>

            <form className="panel specialist-form" id="specialist-documents" onSubmit={submitEvidence} hidden={activeSection!=="documents"}>
              <h3>Подтверждение компетенции</h3>
              <p className="form-help">
                Загрузите PDF или фотографию документа до 5 МБ либо укажите ссылку или номер. Файлы доступны только вам и уполномоченному модератору.
              </p>
              <label htmlFor="evidence-kind">Тип подтверждения</label>
              <select id="evidence-kind" value={evidenceKind} onChange={(event) => setEvidenceKind(event.target.value)}>
                <option value="DIPLOMA">Диплом</option>
                <option value="CERTIFICATE">Сертификат</option>
                <option value="LICENSE">Лицензия / реестровая запись</option>
                <option value="OTHER">Другое</option>
              </select>
              <label htmlFor="evidence-file">Файл документа (PDF, JPEG, PNG)</label>
              <input id="evidence-file" type="file" accept=".pdf,.jpeg,.jpg,.png" disabled={busy} onChange={e=>setEvidenceFile(e.target.files?.[0]??null)} />
              {evidenceFile&&<p>{evidenceFile.name} <button type="button" disabled={busy} onClick={clearEvidenceFile}>Отменить выбор файла</button></p>}
              <label htmlFor="evidence-reference">Ссылка или номер подтверждения</label>
              <input
                id="evidence-reference"
                value={evidenceReference}
                onChange={(event) => setEvidenceReference(event.target.value)}
                placeholder="https://… или номер документа"
                required={!evidenceFile}
                disabled={Boolean(evidenceFile)}
              />
              <button type="submit" disabled={busy||!onboardingReady}>Передать на проверку</button>
              <ul className="specialist-state-list">
                {profile.evidence.map((item) => (
                  <li key={item.id}>
                    <strong>{item.kind}</strong>
                    <span>{item.state} · {topicNames[item.topic_id] || item.topic_id}</span>
                    {item.reference.startsWith("private-document:")&&<a href={`/v1/specialist/evidence/${encodeURIComponent(item.id)}/document`}>Скачать документ</a>}
                  </li>
                ))}
              </ul>
              <button type="button" className="specialist-next" onClick={()=>onNavigate("publication")}>Далее: публикация →</button>
            </form>

            <section className="panel specialist-form" id="specialist-publication" aria-labelledby="publish-title" hidden={activeSection!=="publication"}>
              <h3 id="publish-title">Публикация</h3>
              <p>
                Review профиля: <strong>{profile.review_state}</strong>. Публикация разрешается только после
                проверки профиля и требуемой компетенции.
              </p>
              <div className="specialist-actions">
                <button type="button" onClick={publish} disabled={busy||!onboardingReady}>Проверить и опубликовать</button>
                <button className="secondary-panel-action" type="button" onClick={unpublish} disabled={busy||!onboardingReady}>
                  Снять с публикации
                </button>
              </div>
              <p className="form-help">
                Опубликовано: {profile.published_topics.length
                  ? profile.published_topics.map((topic) => topicNames[topic] || topic).join(", ")
                  : "пока ничего"}.
              </p>
              <button type="button" className="specialist-next" onClick={()=>onNavigate("offers")}>Далее: услуги и время →</button>
            </section>
            <section className="panel specialist-form" id="specialist-offers" aria-labelledby="offer-title" hidden={activeSection!=="offers"}>
              <h3 id="offer-title">Услуги и доступное время</h3>
              <p className="form-help">
                Для платной консультации нужен уже опубликованный продукт вашей организации,
                действующее подтверждение компетенции и одобренный профиль. Тестовых цен и слотов нет.
              </p>
              {ownedProducts.length === 0 ? (
                <p>Опубликованных продуктов пока нет. <a href="/organization">Создать и опубликовать продукт в кабинете организации</a>.</p>
              ) : (
                <form onSubmit={event=>void recoverOffer(event)}>
                  <label htmlFor="specialist-owned-product">Опубликованный продукт</label>
                  <select id="specialist-owned-product" disabled={busy||!!pendingOffer||!!pendingPause} value={selectedProductID}
                    onChange={(event) => setSelectedProductID(event.target.value)}>
                    {ownedProducts.map((product) => (
                      <option key={product.id} value={product.id}>{product.name}</option>
                    ))}
                  </select>
                  <label htmlFor="specialist-offer-topic">Направление консультации</label>
                  <select id="specialist-offer-topic" value={offerTopic} disabled={busy||!!pendingOffer||!!pendingPause} onChange={event=>setOfferTopic(event.target.value)}>{profile.published_topics.map(topic=><option key={topic} value={topic}>{topicNames[topic]??topic}</option>)}</select>
                  <label htmlFor="specialist-priced-amount">Цена консультации, ₽</label>
                  <input id="specialist-priced-amount" value={priceRub} disabled={busy||!!pendingOffer||!!pendingPause} inputMode="decimal"
                    onChange={(event) => setPriceRub(event.target.value)} placeholder="Например, 2500"
                    required />
                  <button type="submit" disabled={busy || !offerOwner || !!pendingOffer || !!pendingPause || !selectedProductID ||
                    !profile.published_topics.includes(offerTopic)}>Сохранить платное предложение</button>
                </form>
              )}
              {pendingOffer&&<div role="status"><p>Состояние создания требует подтверждения.</p><button disabled={busy} onClick={()=>void recoverOffer(undefined,true)}>Проверить сохранение предложения</button><button disabled={busy} onClick={()=>void recoverOffer(undefined,false,true)}>Повторить тот же запрос предложения</button></div>}
              <label htmlFor="specialist-bookable-offer">Предложение для свободного времени</label>
              <select id="specialist-bookable-offer" value={selectedOfferID} disabled={busy||!!pendingOffer||!!pendingPause}
                onChange={(event) => setSelectedOfferID(event.target.value)}>
                <option value="">Выберите опубликованное предложение</option>
                {bookableOffers.filter((offer) => offer.state === "ACTIVE").map((offer) => (
                  <option key={offer.id} value={offer.id}>
                    {topicNames[offer.topic_id] || offer.topic_id} ·
                    {" "}{new Intl.NumberFormat("ru-RU").format(offer.price_minor / 100)} ₽
                  </option>
                ))}
              </select>
              <button type="button" className="secondary-panel-action" onClick={()=>void pausePricedOffer(pendingPause!==null)}
                disabled={busy || !offerOwner || !!pendingOffer || (!selectedOfferID&&!pendingPause)}>
                {pendingPause?"Проверить остановку предложения":"Остановить предложение и изменить цену"}
              </button>
              <button type="button" disabled={busy||!offerOwner||!!pendingOffer||!!pendingPause||!selectedOfferID} onClick={()=>onOpenCalendar(selectedOfferID)}>Добавить доступное время в расписании</button>
              <p>Часовой пояс и проверка свободного времени принадлежат единому календарю специалиста.</p>
            </section>
          </>
        )}
      </div>
    </section>
  );
}
