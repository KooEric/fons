create table analytics.item_margin as
select p.brand, p.category,
       sum(i.quantity * (i.unit_price - i.discount)) as item_revenue,
       sum(i.quantity * (i.unit_price - i.discount - p.unit_cost)) as gross_margin
from order_items i
join orders o on o.id = i.order_id
join products p on p.id = i.product_id
where o.status = 'delivered'
group by 1, 2;
