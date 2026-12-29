import {expect,test} from "@playwright/test";

test("moderator reaches 51st applicant and clears private rows after revocation",async({page})=>{
 const uuid=(n:number)=>"00000000-0000-0000-0000-"+String(n).padStart(12,"0");
 const rows=Array.from({length:51},(_,i)=>({id:uuid(i+1),identity_id:uuid(100+i),display_name:"Queue profile "+(i+1),profession_code:"PSYCHOLOGIST",review_state:"PENDING",profile_complete:true,evidence:[]}));
 const cursor=rows[49].id+":1234567890000000";
 const headers={"X-APGIC-Admin-Identity":uuid(999)};
 let revoked=false, changedIdentity=false, stale=false;
 await page.route("**/v1/admin/overview",route=>route.fulfill({status:403,json:{}}));
 await page.route(/\/v1\/admin\/specialists\/pending(?:\?|$)/,route=>{
  const after=new URL(route.request().url()).searchParams.get("after");
  if(revoked)return route.fulfill({status:403,json:{}});
  if(after){
   expect(after).toBe(cursor);
   if(stale)return route.fulfill({status:409,json:{}});
   return route.fulfill({headers:changedIdentity?{"X-APGIC-Admin-Identity":uuid(998)}:headers,json:{profiles:rows.slice(50)}});
  }
  return route.fulfill({headers,json:{profiles:rows.slice(0,50),next_cursor:cursor}});
 });
 await page.goto("/admin");
 const queue=page.getByRole("region",{name:"Очередь модерации специалистов"});
 await expect(queue.getByRole("heading",{name:"Queue profile 50",exact:true})).toBeVisible();
 await queue.getByRole("button",{name:"Следующая страница очереди"}).click();
 const last=queue.getByRole("heading",{name:"Queue profile 51",exact:true});
 await expect(last).toBeVisible();
 await expect(queue.getByRole("heading",{name:"Queue profile 1",exact:true})).toHaveCount(0);
 await queue.getByRole("button",{name:"Одобрить профиль"}).click();
 await expect(queue.getByRole("region",{name:"Подтверждение решения"})).toBeVisible();
 await queue.getByRole("button",{name:"Обновить",exact:true}).click();
 await expect(queue.getByRole("heading",{name:"Queue profile 50",exact:true})).toBeVisible();
 await expect(queue.getByRole("region",{name:"Подтверждение решения"})).toHaveCount(0);
 changedIdentity=true;
 await queue.getByRole("button",{name:"Следующая страница очереди"}).click();
 await expect(queue.getByText("Сессия модератора изменилась. Проверьте доступ.",{exact:true})).toBeVisible();
 await expect(queue.getByRole("heading",{name:"Queue profile 51",exact:true})).toHaveCount(0);
 changedIdentity=false;
 await queue.getByRole("button",{name:"Обновить",exact:true}).click();
 await expect(queue.getByRole("heading",{name:"Queue profile 50",exact:true})).toBeVisible();
 stale=true;
 await queue.getByRole("button",{name:"Следующая страница очереди"}).click();
 await expect(queue.getByText("Очередь изменилась. Обновите список.",{exact:true})).toBeVisible();
 stale=false;
 await queue.getByRole("button",{name:"Обновить",exact:true}).click();
 await expect(queue.getByRole("heading",{name:"Queue profile 50",exact:true})).toBeVisible();
 revoked=true;
 await queue.getByRole("button",{name:"Следующая страница очереди"}).click();
 await expect(queue.getByText("Нет полномочий модератора.",{exact:true})).toBeVisible();
 await expect(queue.getByRole("button",{name:"Одобрить профиль"})).toHaveCount(0);
 await expect(queue.getByRole("heading",{name:"Queue profile 50",exact:true})).toHaveCount(0);
});
