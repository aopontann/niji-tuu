-- DataGripで自動生成したDDL
create table categories
(
    id         varchar(30)                        not null
        primary key,
    name       varchar(100)                       not null,
    created_at datetime default CURRENT_TIMESTAMP not null,
    updated_at datetime default CURRENT_TIMESTAMP not null on update CURRENT_TIMESTAMP
);

create table keywords
(
    role_id        varchar(30)                        not null
        primary key,
    name           varchar(100)                       not null,
    category_id    varchar(30)                        not null,
    channel_id     varchar(30)                        not null,
    inclusion_list varchar(1000)     default ''                not null,
    exclusion_list varchar(1000)     default ''                not null,
    created_at     datetime default CURRENT_TIMESTAMP not null,
    updated_at     datetime default CURRENT_TIMESTAMP not null on update CURRENT_TIMESTAMP,
    constraint name
        unique (name)
);

create table users
(
    token      varchar(300)                         not null
        primary key,
    song       tinyint(1) default 0                 not null,
    info       tinyint(1) default 0                 not null,
    created_at datetime   default CURRENT_TIMESTAMP not null,
    updated_at datetime   default CURRENT_TIMESTAMP not null on update CURRENT_TIMESTAMP
);

create table videos
(
    id                   varchar(11)                        not null
        primary key,
    title                varchar(100)                       not null,
    duration             varchar(20)                        not null,
    content              varchar(20)                        not null,
    scheduled_start_time datetime                           not null,
    created_at           datetime default CURRENT_TIMESTAMP not null,
    updated_at           datetime default CURRENT_TIMESTAMP not null on update CURRENT_TIMESTAMP
);

create table streams
(
    id                   varchar(11)                        not null
        primary key,
    channel_id           varchar(24)                        not null,
    title                varchar(200)                       not null,
    status               enum('live', 'upcoming', 'ended', 'video', 'short') not null,
    published_at         datetime                           null,
    scheduled_start_time datetime                           null,
    actual_start_time    datetime                           null,
    actual_end_time      datetime                           null,
    duration_seconds     bigint unsigned                    null,
    view_count           bigint unsigned                    null,
    concurrent_viewers   bigint unsigned                    null,
    created_at           datetime default CURRENT_TIMESTAMP not null,
    updated_at           datetime default CURRENT_TIMESTAMP not null on update CURRENT_TIMESTAMP,
    key idx_streams_channel_id (channel_id),
    key idx_streams_created_at (created_at)
);

create table vtubers
(
    id                  varchar(24)                            not null
        primary key,
    name                varchar(100)                           not null,
    item_count          int          default 0                 not null,
    playlist_latest_url varchar(300) default ''                not null,
    created_at          datetime     default CURRENT_TIMESTAMP not null,
    updated_at          datetime     default CURRENT_TIMESTAMP not null on update CURRENT_TIMESTAMP
);

