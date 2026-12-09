-- Revenue: delivered orders only. total_amount already includes shipping fees and coupons.
create table analytics.delivered_revenue as
select date_trunc('day', cast(o.created_at as timestamp)) as day, o.channel, c.country,
       sum(o.total_amount) as revenue, count(*) as orders
from orders o
join customers c on c.id = o.customer_id
where o.status = 'delivered'
group by 1, 2, 3;
