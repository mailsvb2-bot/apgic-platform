"use client";


import { FormEvent, useEffect, useRef, useState } from "react";
import {ConsultationPackageConfigurationPanel} from "../../src/consultation-package-configuration";
import {organizationWorkspaceBootstrap,organizationWorkspaceIdentity,OrganizationWorkspaceScopeError,requireOrganizationWorkspaceIdentity,requireWorkspaceOrganization,requireWorkspaceOrganizations,requireWorkspaceProduct,requireWorkspaceProducts,workspacePath,type WorkspaceDirection as Direction,type WorkspaceOrganization as Organization,type WorkspaceProduct as Product} from "../../../../packages/contracts/src/organization-workspace";

class RequestFailure extends Error{
 constructor(message:string,readonly status:number,readonly code?:string){super(message);}
}
async function requestJSON(path:string,signal:AbortSignal,expected?:string,init:RequestInit={}){
 const response=await fetch(path,{...init,cache:"no-store",credentials:"same-origin",redirect:"error",signal,
   headers:{"content-type":"application/json",...(expected?{[organizationWorkspaceIdentity]:expected}:{})}});
 const payload=await response.json().catch(()=>({}));
 if(!response.ok)throw new RequestFailure(payload?.message_safe||"Не удалось выполнить действие.",response.status,payload?.code);
 return {payload,identity:requireOrganizationWorkspaceIdentity(response.headers.get(organizationWorkspaceIdentity),expected)};
}
const uncertain=(e:unknown)=>!(e instanceof RequestFailure)||e.status===408||e.status>=500;
const denied=(e:unknown)=>e instanceof OrganizationWorkspaceScopeError||e instanceof RequestFailure&&(e.status===401||e.status===403);

export function OrganizationWorkspace() {
  const [organization, setOrganization] = useState<Organization | null>(null);
  const [organizations, setOrganizations] = useState<Organization[]>([]);
  const [organizationName, setOrganizationName] = useState("");
  const [directionName, setDirectionName] = useState("");
  const [directionType, setDirectionType] = useState("SERVICE");
  const [notice, setNotice] = useState("Загружаем организации…");
  const [busy, setBusy] = useState(true);
  const [organizationsReady, setOrganizationsReady] = useState(false);
  const [productsReady, setProductsReady] = useState(false);
  const [products, setProducts] = useState<Product[]>([]);
  const [productName, setProductName] = useState("");
  const [productDirectionID, setProductDirectionID] = useState("");
  const [commercialOwnerRef, setCommercialOwnerRef] = useState("");
  const [authorRefs, setAuthorRefs] = useState("");
  const [revenueBeneficiaryRef, setRevenueBeneficiaryRef] = useState("");
  const owner=useRef<string|null>(null),selected=useRef<string|null>(null),generation=useRef(0),working=useRef(false),activeRequest=useRef<AbortController|null>(null);
  function resetFields(next:Organization|null){
    selected.current=next?.id??null;setOrganization(next);setProducts([]);setProductsReady(false);
    setDirectionName("");setDirectionType("SERVICE");setProductName("");setProductDirectionID("");
    setCommercialOwnerRef(next?"organization/"+next.id:"");setAuthorRefs("");setRevenueBeneficiaryRef("");
  }
  function invalidate(message="Подтверждаем текущую сессию…"){
    generation.current++;activeRequest.current?.abort();activeRequest.current=null;working.current=false;owner.current=null;
    setOrganizations([]);setOrganizationsReady(false);setOrganizationName("");resetFields(null);setBusy(false);setNotice(message);
  }
  function begin(){
    if(working.current||document.visibilityState!=="visible")return null;
    working.current=true;const epoch=generation.current,controller=new AbortController();activeRequest.current=controller;setBusy(true);
    const current=()=>epoch===generation.current&&activeRequest.current===controller&&document.visibilityState==="visible";
    let timer:number|undefined;
    const call=async(path:string,expected?:string,init:RequestInit={})=>{
      if(!current())throw new OrganizationWorkspaceScopeError();
      // Keep session/navigation cancellation separate from an ordinary
      // request timeout: the current account may still reconcile a write.
      const requestController=new AbortController(),abort=()=>requestController.abort();
      controller.signal.addEventListener("abort",abort,{once:true});timer=window.setTimeout(abort,15000);
      try{return await requestJSON(path,requestController.signal,expected,init);}
      finally{clearTimeout(timer);controller.signal.removeEventListener("abort",abort);}
    };
    return {current,call,done:()=>{if(current()){activeRequest.current=null;working.current=false;setBusy(false);}}};
  }
  type Operation=NonNullable<ReturnType<typeof begin>>;
  function fail(op:Operation,e:unknown,fallback:string){
    if(!op.current())return;
    if(denied(e)){invalidate("Сессия или организация изменилась. Повторите загрузку организаций.");return;}
    setNotice(e instanceof RequestFailure?e.message:fallback);
  }
  async function loadProducts(op:Operation,identity:string,organizationID:string){
    if(!op.current()||owner.current!==identity||selected.current!==organizationID)return false;
    setProducts([]);setProductsReady(false);
    try{
      const data=await op.call(workspacePath(organizationID,"products"),identity);
      const rows=requireWorkspaceProducts(data.payload,organizationID);
      if(!op.current()||owner.current!==identity||selected.current!==organizationID)return false;
      setProducts(rows);setProductsReady(true);return true;
    }catch(error){fail(op,error,"Продукты пока не удалось загрузить.");return false;}
  }
  async function loadOrganizations(){
    invalidate("Загружаем организации…");const op=begin();if(!op)return;
    try{
      const response=await op.call(workspacePath());
      const rows=requireWorkspaceOrganizations(response.payload);
      if(!op.current())return;
      owner.current=response.identity;setOrganizations(rows);setOrganizationsReady(true);
      if(rows.length){resetFields(rows[0]);if(await loadProducts(op,response.identity,rows[0].id)&&op.current())setNotice("Организации загружены.");}
      else setNotice("Создайте организацию, чтобы открыть рабочее пространство.");
    }catch(error){
      if(!op.current())return;
      if(error instanceof RequestFailure&&error.status===401&&error.code==="CLIENT_SESSION_REQUIRED"){
        owner.current=organizationWorkspaceBootstrap;setOrganizationsReady(true);setNotice("Создайте организацию, чтобы открыть рабочее пространство.");return;
      }
      fail(op,error,"Организации пока не удалось загрузить.");
    }finally{op.done();}
  }
  useEffect(()=>{
    void loadOrganizations();
    const session=()=>void loadOrganizations();
    const visibility=()=>{if(document.visibilityState==="visible")void loadOrganizations();else invalidate();};
    const restore=(event:PageTransitionEvent)=>{if(event.persisted)void loadOrganizations();};
    const hide=()=>invalidate();
    window.addEventListener("apgic:client-session-established",session);document.addEventListener("visibilitychange",visibility);window.addEventListener("pageshow",restore);window.addEventListener("pagehide",hide);
    return()=>{generation.current++;activeRequest.current?.abort();working.current=false;window.removeEventListener("apgic:client-session-established",session);document.removeEventListener("visibilitychange",visibility);window.removeEventListener("pageshow",restore);window.removeEventListener("pagehide",hide);};
  },[]);
  async function openOrganization(next:Organization){
    const identity=owner.current;if(!identity||identity===organizationWorkspaceBootstrap||selected.current===next.id)return;
    const op=begin();if(!op)return;resetFields(next);setNotice(`Загружаем продукты организации «${next.name}»…`);
    try{if(await loadProducts(op,identity,next.id)&&op.current())setNotice(`Открыта организация «${next.name}».`);}finally{op.done();}
  }
  async function retryProductRead(){
    const identity=owner.current;if(!organization||!identity||identity===organizationWorkspaceBootstrap)return;
    const op=begin();if(!op)return;const id=organization.id;setNotice(`Загружаем продукты организации «${organization.name}»…`);
    try{if(await loadProducts(op,identity,id)&&op.current())setNotice(`Открыта организация «${organization.name}».`);}finally{op.done();}
  }
  function applyOrganization(next:Organization){
    setOrganization(next);setOrganizations(current=>current.map(item=>item.id===next.id?next:item));
  }
  async function createOrganization(event:FormEvent){
    event.preventDefault();const identity=owner.current;if(!identity||!organizationsReady)return;
    const op=begin();if(!op)return;
    try{
      const result=await op.call(workspacePath(),identity,{method:"POST",body:JSON.stringify({name:organizationName})});
      const created=requireWorkspaceOrganization(result.payload);
      if(!op.current())return;
      owner.current=result.identity;resetFields(created);setOrganizations(current=>[...current.filter(item=>item.id!==created.id),created]);setOrganizationName("");
      if(await loadProducts(op,result.identity,created.id)&&op.current())setNotice("Организация создана. Вы добавлены как активный владелец.");
    }catch(e){if(op.current()&&uncertain(e)&&!denied(e)){invalidate("Создание организации не подтверждено. Повторите загрузку, не создавая новую организацию вслепую.");}else fail(op,e,"Не удалось создать организацию.");}
    finally{op.done();}
  }
  async function createDirection(event:FormEvent){
    event.preventDefault();const identity=owner.current,id=selected.current;if(!identity||!id||!organization)return;
    const op=begin();if(!op)return;const name=directionName;
    try{
      const result=await op.call(workspacePath(id,"directions"),identity,{method:"POST",body:JSON.stringify({name,direction_type:directionType})});
      const updated=requireWorkspaceOrganization(result.payload,id);if(!op.current())return;
      applyOrganization(updated);setDirectionName("");const created=updated.directions.find(d=>d.status==="ACTIVE"&&d.name===name.trim());
      if(created&&!productDirectionID)setProductDirectionID(created.id);setNotice("Направление создано.");
    }catch(e){if(op.current()&&uncertain(e)&&!denied(e)){invalidate("Создание направления не подтверждено. Повторите загрузку организаций и проверьте список.");}else fail(op,e,"Не удалось создать направление.");}
    finally{op.done();}
  }
  async function createProduct(event:FormEvent){
    event.preventDefault();const identity=owner.current,id=selected.current;if(!identity||!id||!organization||!productsReady)return;
    const op=begin();if(!op)return;
    try{
      const result=await op.call(workspacePath(id,"products"),identity,{method:"POST",body:JSON.stringify({name:productName,direction_id:productDirectionID,commercial_owner_ref:commercialOwnerRef,author_refs:authorRefs.split(",").map(item=>item.trim()).filter(Boolean),revenue_beneficiary_ref:revenueBeneficiaryRef})});
      const created=requireWorkspaceProduct(result.payload,id);if(!op.current())return;
      if(created.status!=="DRAFT")throw new OrganizationWorkspaceScopeError();
      setProducts(current=>[...current.filter(item=>item.id!==created.id),created]);setProductName("");setNotice(`Продукт «${created.name}» создан как черновик.`);
    }catch(e){
      if(op.current()&&uncertain(e)&&!denied(e)){setProducts([]);setProductsReady(false);setProductName("");setNotice("Создание продукта не подтверждено. Повторите загрузку продуктов и проверьте список.");}
      else fail(op,e,"Не удалось создать продукт.");
    }finally{op.done();}
  }
  async function publishProduct(product:Product){
    const identity=owner.current,id=selected.current;if(!identity||!id||!organization||!productsReady||product.owner_id!==id)return;
    const op=begin();if(!op)return;
    try{
      let published:Product|undefined;
      try{
        published=requireWorkspaceProduct((await op.call(workspacePath(id,"products",product.id,"publish"),identity,{method:"POST"})).payload,id,product.id);
        if(published.status!=="PUBLISHED")throw new OrganizationWorkspaceScopeError();
      }catch(e){
        if(!op.current())return;
        if(!uncertain(e)||denied(e))throw e;
        const rows=requireWorkspaceProducts((await op.call(workspacePath(id,"products"),identity)).payload,id);
        if(!op.current())return;published=rows.find(p=>p.id===product.id&&p.status==="PUBLISHED");
        if(!published){setProducts(rows);setNotice("Публикация пока не подтверждена сервером.");return;}
      }
      if(!op.current())return;
      setProducts(current=>current.map(item=>item.id===published!.id?published!:item));setNotice(`Продукт «${published.name}» опубликован.`);
    }catch(e){if(op.current()&&uncertain(e)&&!denied(e)){setProducts([]);setProductsReady(false);setNotice("Публикация не подтверждена. Повторите загрузку продуктов.");}else fail(op,e,"Не удалось опубликовать продукт.");}
    finally{op.done();}
  }
  async function archiveDirection(direction:Direction){
    const identity=owner.current,id=selected.current;if(!identity||!id||!organization||direction.organization_id!==id)return;
    const op=begin();if(!op)return;
    try{
      let updated:Organization;
      try{updated=requireWorkspaceOrganization((await op.call(workspacePath(id,"directions",direction.id,"archive"),identity,{method:"POST"})).payload,id);}
      catch(e){if(!op.current())return;if(!uncertain(e)||denied(e))throw e;updated=requireWorkspaceOrganization((await op.call(workspacePath(id),identity)).payload,id);}
      if(!op.current())return;
      applyOrganization(updated);if(productDirectionID===direction.id)setProductDirectionID("");
      if(!updated.directions.some(d=>d.id===direction.id&&d.status==="ARCHIVED")){setNotice("Архивация направления пока не подтверждена.");return;}
      setNotice(`Направление «${direction.name}» архивировано. История сохранена.`);
    }catch(e){if(op.current()&&uncertain(e)&&!denied(e)){invalidate("Архивация не подтверждена. Повторите загрузку организаций и проверьте состояние направления.");}else fail(op,e,"Не удалось архивировать направление.");}
    finally{op.done();}
  }

  const active = organization?.directions.filter((item) => item.status === "ACTIVE") ?? [];
  const archived = organization?.directions.filter((item) => item.status === "ARCHIVED") ?? [];

  return (
    <section className="organization-workspace" aria-labelledby="organization-workspace-title">
      <div className="start-heading">
        <p className="section-kicker">Рабочее пространство</p>
        <h2 id="organization-workspace-title">Организация и направления</h2>
        <p>Все действия выполняются через реальный APGIC API и текущую подписанную сессию пользователя.</p>
      </div>

      <div className="organization-panels">
        <p className="onboarding-notice" role="status">{notice}</p>

        {organizations.length > 1 ? (
          <section className="panel specialist-form" aria-labelledby="organization-switch-title">
            <h3 id="organization-switch-title">Ваши организации</h3>
            <label htmlFor="organization-switch">Текущая организация</label>
            <select
              id="organization-switch"
              value={organization?.id || ""}
              disabled={busy}
              onChange={(event) => {
                const selected = organizations.find((item) => item.id === event.target.value);
                if (selected) void openOrganization(selected);
              }}
            >
              {organizations.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
            </select>
          </section>
        ) : null}

        {/* The existing owner can create another independent organization using
            the same signed identity. Creation selects the new organization;
            other organizations remain accessible through the existing selector. */}
        <form className="panel specialist-form" onSubmit={createOrganization}>
          <h3>{organization?"Создать ещё одну организацию":"1. Создать организацию"}</h3>
          {organization?<p className="form-help">После создания откроется новая организация. Вернуться к текущей можно через список организаций.</p>:null}
          <label htmlFor="organization-name">Название организации</label>
          <input
            id="organization-name"
            value={organizationName}
            disabled={busy || !organizationsReady}
            onChange={(event) => setOrganizationName(event.target.value)}
            placeholder="Например, Центр развития"
            required
          />
          <button type="submit" disabled={busy || !organizationsReady}>Создать организацию</button>
          {!busy && !organizationsReady ? (
            <button type="button" onClick={() => void loadOrganizations()}>Повторить загрузку организаций</button>
          ) : null}
        </form>
        {organization ? (
          <>
            <section className="panel organization-summary" aria-labelledby="organization-summary-title">
              <h3 id="organization-summary-title">{organization.name}</h3>
              <div className="organization-meta">
                <span>Статус: <strong>{organization.status}</strong></span>
                <span>ID: <code>{organization.id}</code></span>
              </div>
            </section>

            <form className="panel specialist-form" onSubmit={createDirection}>
              <h3>2. Добавить направление</h3>
              <label htmlFor="direction-name">Название направления</label>
              <input
                id="direction-name"
                value={directionName}
                onChange={(event) => setDirectionName(event.target.value)}
                placeholder="Например, Психологическая помощь"
                required
              />
              <label htmlFor="direction-type">Тип направления</label>
              <select
                id="direction-type"
                value={directionType}
                onChange={(event) => setDirectionType(event.target.value)}
              >
                <option value="SERVICE">Услуги</option>
                <option value="EDUCATION">Обучение</option>
                <option value="CONSULTING">Консалтинг</option>
                <option value="GENERAL">Общее</option>
              </select>
              <button type="submit" disabled={busy}>Добавить направление</button>
            </form>

            <form className="panel specialist-form" onSubmit={createProduct}>
              <h3>3. Создать продукт</h3>
              <p className="form-help">
                Публикация разрешена только при явных ролях владельца, коммерческого владельца, авторов и получателя выручки.
              </p>
              <label htmlFor="product-name">Название продукта</label>
              <input
                id="product-name"
                value={productName}
                onChange={(event) => setProductName(event.target.value)}
                placeholder="Например, Первичная консультация"
                required
              />
              <label htmlFor="product-direction">Направление продукта</label>
              <select
                id="product-direction"
                value={productDirectionID}
                onChange={(event) => setProductDirectionID(event.target.value)}
                required
              >
                <option value="">Выберите активное направление</option>
                {active.map((direction) => (
                  <option key={direction.id} value={direction.id}>{direction.name}</option>
                ))}
              </select>
              <label htmlFor="commercial-owner-ref">Коммерческий владелец</label>
              <input
                id="commercial-owner-ref"
                value={commercialOwnerRef}
                onChange={(event) => setCommercialOwnerRef(event.target.value)}
                placeholder={organization ? `organization/${organization.id}` : "organization/..."}
                required
              />
              <label htmlFor="author-refs">Авторы</label>
              <input
                id="author-refs"
                value={authorRefs}
                onChange={(event) => setAuthorRefs(event.target.value)}
                placeholder="identity/...; несколько — через запятую"
                required
              />
              <label htmlFor="revenue-beneficiary-ref">Получатель выручки</label>
              <input
                id="revenue-beneficiary-ref"
                value={revenueBeneficiaryRef}
                onChange={(event) => setRevenueBeneficiaryRef(event.target.value)}
                placeholder="identity/... или organization/..."
                required
              />
              <button type="submit" disabled={busy || !productsReady || active.length === 0}>Создать черновик продукта</button>
            </form>

            <section className="panel" aria-labelledby="organization-products-title">
              <h3 id="organization-products-title">Продукты организации</h3>
              {!productsReady ? (
                <>
                  <p className="form-help">{busy ? "Проверяем продукты…" : "Список продуктов не подтверждён."}</p>
                  {!busy ? <button type="button" onClick={() => void retryProductRead()}>Повторить загрузку продуктов</button> : null}
                </>
              ) : products.length ? (
                <ul className="organization-products">
                  {products.map((product) => (
                    <li key={product.id}>
                      <div>
                        <strong>{product.name}</strong>
                        <span>{product.status} · направление {product.organization_direction_id}</span>
                        <span>Коммерческий владелец: {product.commercial_owner_ref}</span>
                        <span>Авторы: {product.author_refs.join(", ")}</span>
                        <span>Получатель выручки: {product.revenue_beneficiary_ref}</span>
                      </div>
                      {product.status === "DRAFT" ? (
                        <button type="button" disabled={busy} onClick={() => publishProduct(product)}>
                          Опубликовать
                        </button>
                      ) : (
                        <><span className="product-published">Опубликован</span><ConsultationPackageConfigurationPanel key={organization.id+":"+product.id} organizationID={organization.id} productID={product.id} expectedIdentity={owner.current??undefined}/></>
                      )}
                    </li>
                  ))}
                </ul>
              ) : <p className="form-help">Продуктов пока нет.</p>}
            </section>

            <section className="panel" aria-labelledby="active-directions-title">
              <h3 id="active-directions-title">Активные направления</h3>
              {active.length ? (
                <ul className="organization-directions">
                  {active.map((direction) => (
                    <li key={direction.id}>
                      <div>
                        <strong>{direction.name}</strong>
                        <span>{direction.direction_type} · {direction.status}</span>
                      </div>
                      <button type="button" disabled={busy} onClick={() => archiveDirection(direction)}>
                        Архивировать
                      </button>
                    </li>
                  ))}
                </ul>
              ) : <p className="form-help">Активных направлений пока нет.</p>}
            </section>

            {archived.length ? (
              <section className="panel" aria-labelledby="archived-directions-title">
                <h3 id="archived-directions-title">Архив</h3>
                <ul className="organization-directions archived-directions">
                  {archived.map((direction) => (
                    <li key={direction.id}>
                      <div>
                        <strong>{direction.name}</strong>
                        <span>{direction.direction_type} · {direction.status}</span>
                      </div>
                    </li>
                  ))}
                </ul>
              </section>
            ) : null}
          </>
        ) : null}
      </div>
    </section>
  );
}
