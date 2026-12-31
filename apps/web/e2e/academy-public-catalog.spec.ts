import {test,expect} from "@playwright/test";
const ids=Array.from({length:101},(_,i)=>"00000000-0000-0000-0000-"+String(i+1).padStart(12,"0"));
const courses=ids.map((id,i)=>({id,product_id:id,title:"Catalog course "+(i+1),description:"Synthetic visible description",version_id:id,version_no:1,state:"PUBLISHED",access_mode:"FREE",price_minor:0,currency:"RUB"}));
const cursor=ids[99]+"."+"a".repeat(64);
test("public Academy catalog reaches 101st course, exact link and stale refresh",async({page})=>{
 let stale=false,refresh=false;
 await page.route("**/v1/academy/**",route=>{
  const u=new URL(route.request().url()),path=u.pathname;
  if(path==="/v1/academy/courses"){
   if(u.searchParams.has("selected")){
    expect(u.searchParams.get("selected")).toBe(ids[100]);
    return route.fulfill({json:{courses:[courses[100]]}});
   }
   if(u.searchParams.has("after")){
    expect(u.searchParams.get("after")).toBe(cursor);
    if(stale)return route.fulfill({status:409,json:{message_safe:"Список изменился."}});
    return route.fulfill({json:{courses:[courses[100]],after_cursor:cursor}});
   }
   return route.fulfill({json:refresh?{courses:courses.slice(1)}:{courses:courses.slice(0,100),next_cursor:cursor}});
  }
  return route.fulfill({status:401,json:{code:"CLIENT_SESSION_REQUIRED"}});
 });
 await page.goto("/academy?tab=catalog");
 await expect(page.getByRole("heading",{name:"Catalog course 100",exact:true})).toBeVisible();
 await expect(page.getByRole("heading",{name:"Catalog course 101",exact:true})).toHaveCount(0);
 await page.getByRole("button",{name:"Следующие курсы каталога"}).click();
 const last=page.getByRole("heading",{name:"Catalog course 101",exact:true});
 await expect(last).toBeVisible();await expect(last.locator("..").getByRole("button",{name:"Начать бесплатно"})).toBeVisible();
 await page.getByRole("button",{name:"Предыдущие страницы каталога"}).click();
 await expect(page.getByRole("heading",{name:"Catalog course 100",exact:true})).toBeVisible();
 stale=true;
 await page.getByRole("button",{name:"Следующие курсы каталога"}).click();
 await expect(page.getByText(/Каталог временно недоступен: Список изменился/)).toBeVisible();
 await expect(page.getByRole("heading",{name:"Catalog course 100",exact:true})).toHaveCount(0);
 refresh=true;
 await page.getByRole("button",{name:"Обновить каталог"}).click();
 await expect(last).toBeVisible();
 refresh=false;
 await page.goto("/academy?tab=catalog#course-"+ids[100]);
 await expect(last).toBeVisible();
 await expect(page.getByRole("heading",{name:"Catalog course 100",exact:true})).toHaveCount(0);
 await page.getByRole("button",{name:"Весь каталог"}).click();
 await expect(page.getByRole("heading",{name:"Catalog course 100",exact:true})).toBeVisible();
});

test("learner search finds a course beyond the first page and keeps its query when paging",async({page})=>{
 const term="Catalog course",last=page.getByRole("heading",{name:"Catalog course 101",exact:true});
 const requested:string[]=[];
 await page.route("**/v1/academy/**",route=>{
  const u=new URL(route.request().url());if(u.pathname!=="/v1/academy/courses")return route.fulfill({status:401,json:{code:"CLIENT_SESSION_REQUIRED"}});
  requested.push(u.search);
  const q=u.searchParams.get("q"),after=u.searchParams.get("after");
  if(q==="101")return route.fulfill({json:{courses:[courses[100]],search_query:q}});
  if(q===term&&after)return route.fulfill({json:{courses:[courses[100]],search_query:q,after_cursor:cursor}});
  if(q===term)return route.fulfill({json:{courses:courses.slice(0,100),next_cursor:cursor,search_query:q}});
  if(q)return route.fulfill({json:{courses:[],search_query:q}});
  return route.fulfill({json:{courses:courses.slice(0,100),next_cursor:cursor}});
 });
 await page.goto("/academy?tab=catalog");
 const search=page.getByRole("searchbox",{name:"Поиск по названию или описанию курса"});
 await search.fill(term);await page.getByRole("button",{name:"Найти курсы"}).click();
 await expect(page.getByText("Результаты поиска: "+term,{exact:true})).toBeVisible();
 await page.getByRole("button",{name:"Следующие курсы каталога"}).click();await expect(last).toBeVisible();await expect(search).toHaveValue(term);
 expect(requested.some(q=>new URLSearchParams(q).get("q")===term&&new URLSearchParams(q).get("after")===cursor)).toBe(true);
 await page.getByRole("button",{name:"Предыдущие страницы каталога"}).click();await expect(last).toHaveCount(0);
 await search.fill("101");await page.getByRole("button",{name:"Найти курсы"}).click();await expect(last).toBeVisible();await expect(page.getByRole("button",{name:"Следующие курсы каталога"})).toHaveCount(0);
 await search.fill("No results");await page.getByRole("button",{name:"Найти курсы"}).click();await expect(page.getByText("По вашему запросу курсы не найдены.")).toBeVisible();
 await page.getByRole("button",{name:"Сбросить поиск"}).click();await expect(page.getByRole("heading",{name:"Catalog course 100",exact:true})).toBeVisible();await expect(search).toHaveValue("");
});
