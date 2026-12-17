ALTER TABLE videos
    ADD FULLTEXT INDEX idx_videos_title_fulltext (title)
    WITH PARSER NGRAM(min_gram=2, max_gram=2, granularity='char', lower_case=true)
    ADD_COLUMNAR_REPLICA_ON_DEMAND;
