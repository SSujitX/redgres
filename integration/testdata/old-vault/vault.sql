
CREATE TABLE public.project_credentials (
    role_name text NOT NULL,
    encrypted_password text NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) VALUES ('app_shop', 'gAAAAABrNGIKn1At9oQf7lbiOilt5MrLqwmOEuAtxbjnZLfAfOLsZkJIis4xp-0qXZsC01TgWu6k_OlJ0AEargvQR0h-Tcg8JYUobnxM6tMR025b6qOas0F-oVcO-ORA2_3xpztk3iah', '2026-12-30 01:44:42.88995+00');
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) VALUES ('App_Blog', 'gAAAAABrNGIKy15fScQL5kidjx0Ahjj3fbdHEDIKnnVjkt_E4kS6_rN50loVy9Od5GAgOrJU59SNBaQU8Zg0UvFZGzxUS_MJefIlewhPcZSQ_T2DDYQDUtW_QdRqzDBZP5d7BWX1m_Rb', '2026-12-30 01:44:42.934197+00');
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) VALUES ('app_foreign_letters', 'gAAAAABrNGIKgb02fAMCcOv5BFrRD3jqoNKjVO4c-QbfJ2FoSDHZKK50a6lvnz-C_0JYOSEbyVNCfTU-IjskpEAzN0wSgPUiyn483NMLnE-MRIrXHiJGXBF8GG0qsSuNk158L3HwyC7f', '2026-12-30 01:44:42.988148+00');
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) VALUES ('a', 'gAAAAABrNGILu7aIxRYUtGEwya9tsFxgPS8KVvsOAAxqfdfgjkdOGMfQSQG8wlxmWPT9J_K8o0OoNeuISvG9ssoyCSSuzloWNA==', '2026-12-30 01:44:43.038553+00');
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) VALUES ('app_with_the_longest_name_that_postgresql_takes_for_a_role_63_c', 'gAAAAABrNGIL__3VMjprUfWqJYTnTN3m1lvNemBjXerKzHWAde1URQvSmKtzXqHnKXjWwEewRp-r-sqLSK3VtwKXMlIq6EKZSxD7OFkG8vIoTDPzYDMzjYvDzbh91feEDFzSkQn5dALy8vRiOLO1BwMDZ4FdOvosx1cNDeHDgLYhqeEuDfnRQ1uABnmBxqmOiwq3Z_3ByiCBlxe3g4HKRn5LItyeX9Du_ZdhUcDjOGdypiMxWDc4h6X8rJfZ90moVq80V1uumCNMMaELLv8Sbso7m3_ug2EeFgORVa9vYv7dY2n3lJG1Xs5MCnPuukaRT8faTGbjy9USS6D7T4gYbsVNoT5Ken4kq7MYo9bZuttGMN2kwq8GRGVjeTBW4jhM3f81QEw3T3E3ZRNrNXS-brpGKjCMxosJXr0-3VQNMRUpciiTwFX7dl0=', '2026-12-30 01:44:43.07752+00');
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) VALUES ('app_gone', 'gAAAAABrNGILFPmUd5FciGbne6GazKlQiz14GA9-rKITBevj-xQkOT_3DU_DvC6GVpGs2Was4AgWg6GFyIFAWfGu3OQwY-k_XUYhFkbby2_2pS-AGhFhadh7e0vi7RTLCzJEFLgyOWqD', '2026-12-30 01:44:43.118019+00');

ALTER TABLE ONLY public.project_credentials
    ADD CONSTRAINT project_credentials_pkey PRIMARY KEY (role_name);

