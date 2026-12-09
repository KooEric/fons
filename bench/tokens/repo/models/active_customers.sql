-- Active customer: at least one delivered order in the last two months of data (Nov-Dec 2025),
-- not counting the marketplace channel, where the customer belongs to the marketplace.
create table analytics.active_customers as
select distinct o.customer_id
from orders o
where o.status = 'delivered'
  and o.created_at >= '2025-11-01'
  and o.channel <> 'marketplace';
